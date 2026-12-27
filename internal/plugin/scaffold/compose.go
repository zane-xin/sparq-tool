package scaffold

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"

	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-tool/internal/plugin/localplugins"
	"github.com/zane-xin/sparq-tool/internal/plugin/manifest"
)

const protocolPlugin = "github.com/zane-xin/sparq-protocol/plugin"

func named(node ast.Node, name string) bool {
	id, ok := node.(*ast.Ident)
	return ok && id.Name == name
}

func member(node ast.Node, receiver, field string) bool {
	sel, ok := node.(*ast.SelectorExpr)
	return ok && named(ast.Unparen(sel.X), receiver) && sel.Sel.Name == field
}

func packageMember(file *ast.File, expr ast.Expr, path, field string) bool {
	for _, imp := range file.Imports {
		if pkg, err := strconv.Unquote(imp.Path.Value); err == nil && pkg == path {
			name := filepath.Base(path)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			return member(expr, name, field)
		}
	}
	return false
}

// 只认直接赋值、切片复制和脚手架的追加形式。读取字段或丢弃切片并不代表完成了组合。
func connectsDeclaration(file *ast.File, stmt ast.Stmt, param, field string) bool {
	set, ok := stmt.(*ast.AssignStmt)
	if !ok || set.Tok != token.ASSIGN || len(set.Lhs) != 1 || len(set.Rhs) != 1 || !member(set.Lhs[0], param, field) {
		return false
	}
	if named(set.Rhs[0], field) {
		return true
	}
	call, ok := set.Rhs[0].(*ast.CallExpr)
	if !ok {
		return false
	}
	if len(call.Args) == 1 && packageMember(file, call.Fun, "slices", "Clone") {
		return named(call.Args[0], field)
	}
	return named(call.Fun, "append") && len(call.Args) == 2 && call.Ellipsis.IsValid() && member(call.Args[0], param, field) && named(call.Args[1], field)
}

func menuValidation(stmt ast.Stmt, param string) bool {
	test, ok := stmt.(*ast.IfStmt)
	if !ok {
		return false
	}
	init, ok := test.Init.(*ast.AssignStmt)
	if !ok || len(init.Rhs) != 1 {
		return false
	}
	call, ok := init.Rhs[0].(*ast.CallExpr)
	return ok && appliesMenusTo(call, param)
}

// 只允许在组合完成之前返回空清单和错误，避免提前成功的分支绕开新声明。
func returnsEmptyManifest(ret *ast.ReturnStmt) bool {
	if len(ret.Results) != 2 || named(ret.Results[1], "nil") {
		return false
	}
	empty, ok := ret.Results[0].(*ast.CompositeLit)
	return ok && len(empty.Elts) == 0
}

// 脚手架只追加声明，不执行插件代码。索引失效时仅接受 Compose 直接赋值且原样返回的运行方式。
// 动态选择、分支覆盖或向其他函数传递清单地址时，需要通过完整清单导出重新确认。
func scaffoldRuntime(root string) (plugin.RuntimeKind, error) {
	mode, stale := localplugins.IndexedRuntime(root)
	if stale == nil {
		return mode, nil
	}
	path := filepath.Join(root, "manifest", "manifest.go")
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return "", err
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "Compose" || fn.Body == nil || len(fn.Type.Params.List) != 1 || len(fn.Type.Params.List[0].Names) != 1 {
			continue
		}
		param := fn.Type.Params.List[0].Names[0].Name
		for _, stmt := range fn.Body.List {
			if assign, ok := stmt.(*ast.AssignStmt); ok && len(assign.Lhs) == 1 && len(assign.Rhs) == 1 && member(assign.Lhs[0], param, "Runtime") && assign.Tok == token.ASSIGN && mode == "" {
				switch {
				case packageMember(file, assign.Rhs[0], protocolPlugin, "RuntimeBoth"):
					mode = plugin.RuntimeBoth
				case packageMember(file, assign.Rhs[0], protocolPlugin, "RuntimeLocal"):
					mode = plugin.RuntimeLocal
				case packageMember(file, assign.Rhs[0], protocolPlugin, "RuntimeRemote"):
					mode = plugin.RuntimeRemote
				default:
					return "", stale
				}
				continue
			}
			for node := range ast.Preorder(stmt) {
				switch n := node.(type) {
				case *ast.SelectorExpr:
					if member(n, param, "Runtime") {
						return "", stale
					}
				case *ast.UnaryExpr:
					if n.Op == token.AND && named(ast.Unparen(n.X), param) && !menuValidation(stmt, param) {
						return "", stale
					}
				case *ast.AssignStmt:
					for _, lhs := range n.Lhs {
						if named(ast.Unparen(lhs), param) {
							return "", stale
						}
					}
				case *ast.RangeStmt:
					if named(n.Key, param) || named(n.Value, param) {
						return "", stale
					}
				case *ast.ReturnStmt:
					if n != fn.Body.List[len(fn.Body.List)-1] && !returnsEmptyManifest(n) {
						return "", stale
					}
				}
			}
		}
		if mode != "" && len(fn.Body.List) > 0 {
			last, ok := fn.Body.List[len(fn.Body.List)-1].(*ast.ReturnStmt)
			if ok && len(last.Results) == 2 && named(last.Results[0], param) {
				return mode, nil
			}
		}
	}
	return "", stale
}

// 发现索引依赖更新后的清单。绑定和索引有任一步写入失败时，只恢复本次实际改写的生成文件。
func saveBindings(root string, generated manifest.GoGenerateResult, mode plugin.RuntimeKind) (err error) {
	files := append([]manifest.GoGenerateResult{generated}, generated.Providers...)
	originals := map[string][]byte{}
	for _, file := range files {
		if file.Output == "" {
			continue
		}
		src, e := os.ReadFile(file.Output)
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if !bytes.Equal(src, file.Content) {
			originals[file.Output] = src
		}
	}
	defer func() {
		if err == nil {
			return
		}
		for _, file := range files {
			src, ok := originals[file.Output]
			if !ok {
				continue
			}
			current, e := os.ReadFile(file.Output)
			if e != nil || !bytes.Equal(current, file.Content) {
				continue
			}
			if src == nil {
				err = errors.Join(err, os.Remove(file.Output))
			} else {
				err = errors.Join(err, os.WriteFile(file.Output, src, 0644))
			}
		}
	}()
	if err = manifest.WriteGo(generated); err != nil {
		return err
	}
	if err = localplugins.SaveIndex(root, mode); err != nil {
		return fmt.Errorf("更新插件发现索引失败: %w", err)
	}
	return nil
}
