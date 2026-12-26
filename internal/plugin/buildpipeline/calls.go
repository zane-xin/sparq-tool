package buildpipeline

import (
	"encoding/json/v2"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zane-xin/sparq-protocol/contracts/schema"
	"github.com/zane-xin/sparq-protocol/contracts/settings"
	"github.com/zane-xin/sparq-tool/internal/plugin/manifest"
)

// 单独保存审核线索。动态调用或封装无法静态还原时保留位置，不猜测目标，也不参与授权。
type callSite struct {
	File       string `json:"file"`
	Line       int    `json:"line"`
	Function   string `json:"function"`
	Capability string `json:"capability,omitempty"`
	Target     string `json:"target,omitempty"`
	Review     bool   `json:"review,omitempty"`
}

func writeCallReport(root string, item manifest.Manifest) error {
	content, err := CallReport(root, item)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(root, "release", "calls.json"), content)
}

// CallReport 只从本次审核的源码收集线索。发布缓存命中时也重新收集，避免夹带上一次的调用记录。
func CallReport(root string, item manifest.Manifest) ([]byte, error) {
	report := struct {
		Code    string     `json:"code"`
		Version string     `json:"version"`
		Scope   string     `json:"scope"`
		Calls   []callSite `json:"calls"`
	}{Code: item.Metadata.Code, Version: item.Metadata.Version, Scope: "本插件非测试 Go 源文件中可识别的 Call、CallTarget、Invoke 和请求构造，含标准设置读取接口。外部依赖内部的封装调用需另行核对。"}
	set := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "vendor" || entry.Name() == "node_modules" || entry.Name() == "release" || entry.Name() == "frontend") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || !entry.Type().IsRegular() {
			return nil
		}
		file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		constants := map[string]string{}
		handlesSettings := false
		for _, imp := range file.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			alias := filepath.Base(path)
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			switch path {
			case "github.com/zane-xin/sparq-protocol/contracts/schema":
				constants[alias+".CapabilityRuntimeExecute"] = schema.CapabilityRuntimeExecute
			case "github.com/zane-xin/sparq-protocol/contracts/settings":
				constants[alias+".CapabilityGetValues"] = settings.CapabilityGetValues
				constants[alias+".CapabilityGetInstanceValues"] = settings.CapabilityGetInstanceValues
			case "github.com/zane-xin/sparq-protocol/facades/settings":
				handlesSettings = true
			}
		}
		for _, node := range file.Decls {
			gen, ok := node.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				v := spec.(*ast.ValueSpec)
				for i, value := range v.Values {
					if i < len(v.Names) {
						constants[v.Names[i].Name] = constantName(value, constants)
					}
				}
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn := call.Fun
			switch expr := fn.(type) {
			case *ast.IndexExpr:
				fn = expr.X
			case *ast.IndexListExpr:
				fn = expr.X
			}
			selector, ok := fn.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			site := callSite{File: filepath.ToSlash(relative), Line: set.Position(call.Pos()).Line, Function: selector.Sel.Name}
			var value ast.Expr
			switch site.Function {
			case "Call":
				if len(call.Args) >= 4 {
					value = call.Args[len(call.Args)-2]
					if len(call.Args) == 5 {
						site.Target = selectorField(call.Args[2], "Plugin", constants)
					}
				}
				if len(call.Args) == 2 {
					site.Capability = selectorField(call.Args[1], "Capability", constants)
				}
			case "Invoke", "CallTarget":
				if len(call.Args) == 3 {
					site.Target = selectorField(call.Args[1], "Plugin", constants)
					site.Capability = selectorField(call.Args[2], "Capability", constants)
				}
			case "GetValues", "GetInstanceValues":
				if !handlesSettings {
					return true
				}
				if site.Function == "GetValues" {
					site.Capability = settings.CapabilityGetValues
				} else {
					site.Capability = settings.CapabilityGetInstanceValues
				}
			case "NewRequest", "NewRequestFromName":
				if len(call.Args) == 2 {
					value = call.Args[0]
				}
			default:
				return true
			}
			if value != nil {
				site.Capability = constantName(value, constants)
			}
			site.Review = site.Capability == "" || ((site.Function == "Invoke" || site.Function == "CallTarget" || len(call.Args) == 5) && site.Target == "")
			report.Calls = append(report.Calls, site)
			return true
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("收集插件 %s 跨插件调用失败: %w", item.Metadata.Code, err)
	}
	content, err := json.Marshal(report, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	return append(content, '\n'), nil
}

func selectorField(expr ast.Expr, field string, constants map[string]string) string {
	if lit, ok := expr.(*ast.CompositeLit); ok {
		for _, el := range lit.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == field {
					return constantName(kv.Value, constants)
				}
			}
		}
	}
	return ""
}

func constantName(expr ast.Expr, constants map[string]string) string {
	switch n := expr.(type) {
	case *ast.BasicLit:
		if n.Kind == token.STRING {
			value, _ := strconv.Unquote(n.Value)
			return value
		}
	case *ast.SelectorExpr:
		if alias, ok := n.X.(*ast.Ident); ok {
			return constants[alias.Name+"."+n.Sel.Name]
		}
	case *ast.Ident:
		return constants[n.Name]
	case *ast.BinaryExpr:
		if n.Op == token.ADD {
			a, b := constantName(n.X, constants), constantName(n.Y, constants)
			if a != "" && b != "" {
				return a + b
			}
		}
	}
	return ""
}
