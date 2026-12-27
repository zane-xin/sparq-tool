package scaffold

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zane-xin/sparq-protocol/events"
	"github.com/zane-xin/sparq-tool/internal/plugin/manifest"
)

// MakeOptions 只在首次创建时使用，后续策略与方法名由开发者在 manifest/ 维护。
type MakeOptions struct {
	Dir, Kind, Name  string
	Expression, Job  string
	Target, Contract string
}

var businessName = regexp.MustCompile("^[A-Z][a-zA-Z0-9]*$")
var wordBoundary = regexp.MustCompile("([a-z0-9])([A-Z])")

func (opts MakeOptions) sources(module, code string, localEvent bool) (field, entry, relative, body string, err error) {
	name := strings.ToLower(wordBoundary.ReplaceAllString(opts.Name, "${1}_${2}"))
	field = map[string]string{"cap": "Caps", "job": "Jobs", "schedule": "Schedules", "hook": "Hooks", "event": "Events", "hook-listener": "HookListeners", "event-listener": "EventListeners"}[opts.Kind]
	if field == "" {
		err = fmt.Errorf("不支持的创建命令 %q", opts.Kind)
		return
	}
	local := name
	if opts.Kind == "cap" {
		local = code + "." + name
	}
	if opts.Kind == "event" || opts.Kind == "hook" {
		local = strings.Replace(name, "_", ".", 1)
		if opts.Kind == "event" && !strings.Contains(local, ".") {
			err = fmt.Errorf("事件名必须包含领域和动作，例如 OrderPaid")
			return
		}
	}
	entry = fmt.Sprintf("{Name:%q", local)
	relative = filepath.Join("app", opts.Kind, name+".go")
	switch opts.Kind {
	case "job", "schedule":
		if opts.Kind == "schedule" {
			if opts.Expression == "" {
				opts.Expression = "@daily"
			}
			entry += fmt.Sprintf(",Expression:%q", opts.Expression)
			if opts.Job != "" {
				entry += fmt.Sprintf(",Job:%q}", opts.Job)
				relative = ""
				return
			}
		}
		body = fmt.Sprintf("package %s\nimport \"context\"\n\n// %s 由宿主按清单调用。返回错误时由执行器记录失败。\nfunc %s(ctx context.Context) error {return nil}\n", opts.Kind, opts.Name, opts.Name)
	case "cap":
		entry += fmt.Sprintf(",Provider:%q", name)
		relative = filepath.Join("app", "provider", name+".go")
		body = fmt.Sprintf("package provider\nimport \"context\"\n\n// %s 提供 %s 能力。请求和结果类型可按业务补充。\ntype %s struct{}\nfunc (%s) %s(ctx context.Context)error{return nil}\n", opts.Name, local, opts.Name, opts.Name, opts.Name)
	case "hook", "event":
		relative = filepath.Join("contract", name+".go")
		ref := module + "/contract." + opts.Name
		if opts.Kind == "event" {
			entry += fmt.Sprintf(",Payload:capability.SchemaRef{Ref:%q,Version:\"v1\"}", ref)
			body = fmt.Sprintf("package contract\n\n// %s 是 %s 发布后可供其他插件订阅的公开数据。\ntype %s struct{}\n", opts.Name, local, opts.Name)
		} else {
			entry += fmt.Sprintf(",Input:capability.SchemaRef{Ref:%q,Version:\"v1\"},Patch:capability.SchemaRef{Ref:%q,Version:\"v1\"}", ref+"Input", ref+"Patch")
			body = fmt.Sprintf(`package contract
import "github.com/zane-xin/sparq/hooks"
// %[1]sInput 仅包含监听方允许读取的业务数据。
type %[1]sInput struct{}
// %[1]sPatch 仅包含发起方允许监听器建议修改的字段。
type %[1]sPatch struct{}
type %[1]sResult = hooks.HookResult[%[1]sPatch]
`, opts.Name)
		}
	case "hook-listener", "event-listener":
		kind := strings.TrimSuffix(opts.Kind, "-listener")
		relative = filepath.Join("app", kind, name+".go")
		owner, target, qualified := strings.Cut(opts.Target, ":")
		if !qualified {
			target = owner
			owner = code
		}
		if target == "" {
			err = fmt.Errorf("监听器 %s 缺少 --target", opts.Name)
			return
		}
		wildcard := strings.ContainsAny(target, "*#")
		if kind == "hook" && wildcard {
			err = fmt.Errorf("Hook 不能通配订阅")
			return
		}
		if kind == "event" {
			if err = events.ValidatePattern(opts.Target); err != nil {
				return
			}
			if wildcard && !qualified {
				err = fmt.Errorf("事件通配必须指定插件命名空间")
				return
			}
		}
		entry += fmt.Sprintf(",%s:%q", strings.TrimSuffix(field, "Listeners"), opts.Target)
		if wildcard {
			body = fmt.Sprintf("package event\nimport (\"context\"; \"github.com/zane-xin/sparq/events\")\n// %s 按事件名和版本解析对应载荷。\nfunc %s(ctx context.Context,event events.Envelope) error{return nil}\n", opts.Name, opts.Name)
			break
		}
		contractName := manifest.MethodName(target)
		if kind == "event" && !qualified && !localEvent {
			if payload, known := manifest.ResourceEventPayload(target); known {
				i := strings.LastIndexByte(payload.Ref, '.')
				opts.Contract, contractName = payload.Ref[:i], payload.Ref[i+1:]
				entry += fmt.Sprintf(",Version:%q", payload.Version)
			}
		} else if owner == code {
			opts.Contract = module + "/contract"
		}
		if opts.Contract == "" {
			err = fmt.Errorf("监听 %s 必须通过 --contract 指定公开 Go 包", opts.Target)
			return
		}
		if !businessName.MatchString(contractName) {
			err = fmt.Errorf("目标名称无效 %q", target)
			return
		}
		if kind == "hook" {
			result := "contract." + contractName + "Result"
			if owner != code {
				result = "hooks.HookResult[contract." + contractName + "Patch]"
			}
			body = fmt.Sprintf(`package hook
import ("context"; "github.com/zane-xin/sparq/hooks"; contract %q)
// %[2]s 检查输入并返回修改建议或业务拒绝，技术错误交给定义方的失败策略处理。
func %[2]s(ctx context.Context,in contract.%[3]sInput)(%[4]s,error){
var hook hooks.Builder[contract.%[3]sPatch]
return hook.Continue(),nil
}
`, opts.Contract, opts.Name, contractName, result)
		} else {
			body = fmt.Sprintf("package event\nimport (\"context\";contract %q)\n// %s 应按事件 ID 保证业务幂等，失败时返回错误供宿主重试。\nfunc %s(ctx context.Context,event contract.%s)error{return nil}\n", opts.Contract, opts.Name, opts.Name, contractName)
		}
	}
	entry += "}"
	return
}

// Make 先校验所有落点，再写手工维护的文件。生成失败时回退本次新增内容。
func Make(opts MakeOptions) (err error) {
	if !businessName.MatchString(opts.Name) {
		return fmt.Errorf("请输入导出的 Go 名称，例如 OrderPaid，得到 %q", opts.Name)
	}
	root, err := filepath.Abs(opts.Dir)
	if err != nil {
		return err
	}
	path := filepath.Join(root, manifest.DefaultFileName)
	item, err := manifest.Load(path)
	if err != nil {
		return err
	}
	module, ok, err := manifest.Module(root)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%s 缺少 Go 插件 manifest/Compose", root)
	}
	localEvent := false
	if strings.HasSuffix(opts.Kind, "-listener") {
		field := map[string]string{"hook-listener": "Hooks", "event-listener": "Events"}[opts.Kind]
		definitions, err := manifest.Declarations(root)
		if err != nil {
			return err
		}
		if opts.Target == "" {
			if len(definitions[field]) != 1 {
				return fmt.Errorf("%s 请用 --target 指定监听目标，当前插件有 %d 个定义", opts.Name, len(definitions[field]))
			}
			opts.Target = definitions[field][0].Name
		}
		for _, event := range definitions["Events"] {
			if event.Name == opts.Target {
				localEvent = true
				break
			}
		}
	}
	field, entry, relative, body, err := opts.sources(module, item.Code, localEvent)
	if err != nil {
		return err
	}
	mode, err := scaffoldRuntime(root)
	if err != nil {
		return err
	}
	changes, err := prepareDeclaration(root, field, entry)
	if err != nil {
		return err
	}
	if relative != "" {
		handler := filepath.Join(root, relative)
		if _, statErr := os.Lstat(handler); statErr == nil || !os.IsNotExist(statErr) {
			return fmt.Errorf("处理器文件已存在或不可写，不会覆盖 %s", handler)
		}
		changes[handler] = []byte(body)
	}
	originals := map[string][]byte{}
	for file, source := range changes {
		formatted, e := format.Source(source)
		if e != nil {
			return fmt.Errorf("更新 %s 失败: %w", file, e)
		}
		changes[file] = formatted
		if original, e := os.ReadFile(file); e == nil {
			originals[file] = original
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	var written []string
	defer func() {
		if err != nil {
			for _, file := range written {
				if original, ok := originals[file]; ok {
					_ = os.WriteFile(file, original, 0644)
				} else {
					_ = os.Remove(file)
				}
			}
		}
	}()
	for file, source := range changes {
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			return err
		}
		if original, exists := originals[file]; exists {
			current, e := os.ReadFile(file)
			if e != nil || !bytes.Equal(current, original) {
				return fmt.Errorf("文件在生成期间发生变化: %s", file)
			}
			written = append(written, file)
			if err := os.WriteFile(file, source, 0644); err != nil {
				return err
			}
		} else {
			f, e := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
			if e != nil {
				return e
			}
			written = append(written, file)
			_, e = f.Write(source)
			closeErr := f.Close()
			if e != nil {
				return e
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}
	generated, err := manifest.GenerateGo(manifest.GoGenerateOptions{ManifestPath: path})
	if err != nil {
		return err
	}
	if generated.Output == "" {
		return fmt.Errorf("bootstrap/register.go 未接入 registerGenerated(runtime, declaration)，请先接入生成绑定")
	}
	return saveBindings(root, generated, mode)
}

// 只在脚手架约定的切片末尾追加。找不到唯一组合位置时拒绝修改，避免破坏手写控制流。
func prepareDeclaration(root, field, entry string) (map[string][]byte, error) {
	changes := map[string][]byte{}
	name := strings.ToLower(wordBoundary.ReplaceAllString(field, "${1}_${2}"))
	if field == "Events" {
		name = "event"
	}
	path := filepath.Join(root, "manifest", name+".go")
	src, err := os.ReadFile(path)
	if err == nil {
		fset := token.NewFileSet()
		file, e := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
		if e != nil {
			return nil, e
		}
		var list *ast.CompositeLit
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				v := spec.(*ast.ValueSpec)
				if len(v.Names) == 1 && v.Names[0].Name == field && len(v.Values) == 1 {
					if list != nil {
						return nil, fmt.Errorf("%s 重复声明 %s", path, field)
					}
					list, _ = v.Values[0].(*ast.CompositeLit)
				}
			}
		}
		if list == nil {
			return nil, fmt.Errorf("%s 找不到可追加的 %s 声明", path, field)
		}
		slice, ok := list.Type.(*ast.ArrayType)
		if !ok || slice.Len != nil || !packageMember(file, slice.Elt, protocolPlugin, strings.TrimSuffix(field, "s")) {
			return nil, fmt.Errorf("%s 的 %s 必须是 []plugin.%s", path, field, strings.TrimSuffix(field, "s"))
		}
		offset := fset.Position(list.Rbrace).Offset
		prefix := ""
		if len(list.Elts) > 0 && !bytes.HasSuffix(bytes.TrimSpace(src[:offset]), []byte(",")) {
			last := fset.Position(list.Elts[len(list.Elts)-1].End()).Offset
			if !bytes.Contains(src[last:offset], []byte(",")) {
				prefix = ","
			}
		}
		changes[path] = []byte(string(src[:offset]) + prefix + "\n" + entry + ",\n" + string(src[offset:]))
	} else if !os.IsNotExist(err) {
		return nil, err
	} else {
		imports := "\"github.com/zane-xin/sparq-protocol/plugin\""
		if field == "Hooks" || field == "Events" {
			imports += "; \"github.com/zane-xin/sparq-protocol/capability\""
		}
		changes[path] = []byte(fmt.Sprintf("package manifest\nimport (%s)\n\n// %s 声明随插件版本发布的策略，方法绑定由 Tool 维护。\nvar %s=[]plugin.%s{%s,}\n", imports, field, field, strings.TrimSuffix(field, "s"), entry))
	}
	compose := filepath.Join(root, "manifest", "manifest.go")
	src, err = os.ReadFile(compose)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, compose, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var offset int
	var param string
	connected := false
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Compose" || fn.Body == nil || fn.Recv != nil || len(fn.Type.Params.List) != 1 || len(fn.Type.Params.List[0].Names) != 1 {
			continue
		}
		param = fn.Type.Params.List[0].Names[0].Name
		for _, stmt := range fn.Body.List {
			if connectsDeclaration(file, stmt, param, field) {
				if connected || offset != 0 {
					return nil, fmt.Errorf("%s 的 %s 重复接入或在校验之后接入", compose, field)
				}
				connected = true
				continue
			}
			found := false
			conflict := false
			ast.Inspect(stmt, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok && appliesMenusTo(call, param) {
					found = true
				}
				if call, ok := node.(*ast.CallExpr); ok && len(call.Args) == 1 && named(call.Args[0], param) && packageMember(file, call.Fun, protocolPlugin, "ValidateManifest") {
					found = true
				}
				if ret, ok := node.(*ast.ReturnStmt); ok && ret != fn.Body.List[len(fn.Body.List)-1] && !returnsEmptyManifest(ret) {
					conflict = true
				}
				if member(node, param, field) || named(node, field) {
					conflict = true
				}
				return true
			})
			if conflict {
				return nil, fmt.Errorf("%s 已手动设置 %s，无法确定追加位置", compose, field)
			}
			if found {
				if offset > 0 {
					return nil, fmt.Errorf("%s 有多处校验，无法确定追加位置", compose)
				}
				offset = fset.Position(stmt.Pos()).Offset
			}
		}
	}
	if connected {
		return changes, nil
	}
	if offset == 0 {
		return nil, fmt.Errorf("%s 缺少唯一的 Compose 校验位置", compose)
	}
	changes[compose] = []byte(string(src[:offset]) + fmt.Sprintf("%s.%s = append(%s.%s,%s...)\n", param, field, param, field, field) + string(src[offset:]))
	return changes, nil
}

// Menus().ApplyTo(&base) 合入菜单时会校验整份清单。只识别指向 Compose 参数的调用，
// 避免把其他对象的 ApplyTo 当作新声明的插入位置。
func appliesMenusTo(call *ast.CallExpr, param string) bool {
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "ApplyTo" || len(call.Args) != 1 {
		return false
	}
	receiver, ok := method.X.(*ast.CallExpr)
	if !ok || len(receiver.Args) != 0 {
		return false
	}
	menus, ok := receiver.Fun.(*ast.Ident)
	if !ok || menus.Name != "Menus" {
		return false
	}
	address, ok := call.Args[0].(*ast.UnaryExpr)
	if !ok || address.Op != token.AND {
		return false
	}
	target, ok := address.X.(*ast.Ident)
	return ok && target.Name == param
}
