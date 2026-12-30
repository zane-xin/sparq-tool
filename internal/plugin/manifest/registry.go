package manifest

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/zane-xin/sparq-protocol/capability"
	"github.com/zane-xin/sparq-protocol/site"
)

// Module 解析公开契约与处理器所在的 Go 模块，纯前端包不具有该入口。
func Module(root string) (string, bool, error) {
	path, ok, err := resolveManifestModule(root)
	return strings.TrimSuffix(path, "/manifest"), ok, err
}

// MethodName 保留显式方法优先级。能力只按最后一段匹配，Provider 单独限定作用域。
func MethodName(name string) string {
	var result strings.Builder
	upper := true
	for _, r := range name {
		if r == '.' || r == '_' || r == '-' {
			upper = true
			continue
		}
		if upper {
			r = unicode.ToUpper(r)
			upper = false
		}
		result.WriteRune(r)
	}
	return result.String()
}

type declaration struct {
	Name, Method, Provider, Job, Event, Hook, Version string
	Input, Output, Patch, Payload                     capability.SchemaRef
	originalProvider                                  string
	fixedService, extensionService                    bool
	typeErr                                           error
}

var fields = map[string]string{
	"Job": "Jobs", "Schedule": "Schedules", "Cap": "Caps", "Hook": "Hooks", "HookListener": "HookListeners",
	"Event": "Events", "EventListener": "EventListeners", "DirectiveDeclaration": "SiteDirectives",
}

// Declarations 读取开发者维护的 Go 声明。Method 不随协议序列化，因此必须在生成期解析。
// 只接受字面量和静态字符串常量；不能唯一确定的声明给出源码位置，不猜测绑定目标。
func Declarations(root string) (map[string][]declaration, error) {
	return declarations(root, map[string]string{})
}
func declarations(root string, constants map[string]string) (map[string][]declaration, error) {
	records := map[string][]declaration{}
	set := token.NewFileSet()
	files, err := goFiles(filepath.Join(root, "manifest"), set)
	if err != nil {
		return nil, err
	}
	module, err := readGoModulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	if contracts, err := goFiles(filepath.Join(root, "app", "contract"), set); err == nil {
		collectConstants(contracts, constants, module+"/app/contract.")
	}
	collectConstants(files, constants, "")
	selected := composeDeclarations(files)
	seen := map[string]bool{}
	for _, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			if err != nil {
				return false
			}
			switch node.(type) {
			case *ast.FuncDecl, *ast.ValueSpec:
				return selected[node]
			}
			lit, ok := node.(*ast.CompositeLit)
			if !ok {
				return true
			}
			typeExpr := lit.Type
			if arr, ok := typeExpr.(*ast.ArrayType); ok {
				typeExpr = arr.Elt
			}
			sel, ok := typeExpr.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg := selectorPackage(file, sel)
			service := serviceDeclaration(pkg, sel.Sel.Name)
			if !service && pkg != "github.com/zane-xin/sparq-protocol/plugin" && pkg != "github.com/zane-xin/sparq-protocol/site" {
				return true
			}
			field, ok := fields[sel.Sel.Name]
			if service {
				field, ok = "Services", true
			}
			if !ok {
				return true
			}
			literals := []*ast.CompositeLit{lit}
			if _, ok := lit.Type.(*ast.ArrayType); ok {
				literals = nil
				for _, el := range lit.Elts {
					entry, ok := el.(*ast.CompositeLit)
					if !ok {
						err = fmt.Errorf("%s 的 %s 需要静态声明", set.Position(el.Pos()), field)
						return false
					}
					literals = append(literals, entry)
				}
			}
			for _, entry := range literals {
				var d declaration
				mapped := map[string]*string{"Name": &d.Name, "Method": &d.Method, "Provider": &d.Provider, "Job": &d.Job, "Event": &d.Event, "Hook": &d.Hook, "Version": &d.Version}
				if service {
					d.Name = sel.Sel.Name
					mapped = map[string]*string{"Code": &d.Provider}
				}
				for _, element := range entry.Elts {
					kv, ok := element.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					key, ok := kv.Key.(*ast.Ident)
					if !ok {
						continue
					}
					if field == "Caps" || field == "Hooks" || field == "Events" || field == "HookListeners" || field == "EventListeners" {
						if ref := d.contractField(key.Name); ref != nil {
							*ref, err = declaredContract(file, kv.Value, constants)
							if err != nil {
								err = fmt.Errorf("%s 的 %s.%s: %w", set.Position(kv.Pos()), field, key.Name, err)
								// 待所有服务声明收集完毕后再要求静态类型，普通 Cap 允许自行组织参数说明。
								if field == "Caps" {
									d.typeErr, err = err, nil
									continue
								}
								return false
							}
							continue
						}
					}
					dest, ok := mapped[key.Name]
					if !ok {
						continue
					}
					*dest = staticString(file, kv.Value, constants)
					if *dest == "" {
						err = fmt.Errorf("%s 无法静态识别 %s.%s", set.Position(kv.Pos()), field, key.Name)
						return false
					}
				}
				if service {
					records[field] = append(records[field], d)
					continue
				}
				id := field + "." + d.Name
				if field == "Caps" {
					id = d.Provider + "." + id
				}
				if field == "HookListeners" || field == "EventListeners" {
					id = "listener." + d.Name
				}
				if d.Name == "" || seen[id] {
					err = fmt.Errorf("%s 的 %s 名称为空或重复", set.Position(entry.Pos()), id)
					return false
				}
				if d.Method != "" && !ast.IsExported(d.Method) {
					err = fmt.Errorf("%s 的 %s.Method 必须为导出方法", set.Position(entry.Pos()), id)
					return false
				}
				if d.Job != "" && d.Method != "" {
					err = fmt.Errorf("计划 %s 不能同时指定 Job 和 Method", d.Name)
					return false
				}
				seen[id] = true
				records[field] = append(records[field], d)
			}
			return false
		})
		if err != nil {
			return nil, err
		}
	}
	return records, nil
}

// 从 Compose 追踪包内引用，只处理参与组合的声明，避免把测试样本或未使用的备用定义绑定到实例。
func composeDeclarations(files []*ast.File) map[ast.Node]bool {
	symbols := map[string]ast.Node{}
	for _, file := range files {
		for _, node := range file.Decls {
			switch decl := node.(type) {
			case *ast.FuncDecl:
				if decl.Recv == nil {
					symbols[decl.Name.Name] = decl
				}
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					if item, ok := spec.(*ast.ValueSpec); ok {
						for _, name := range item.Names {
							symbols[name.Name] = item
						}
					}
				}
			}
		}
	}
	selected := map[ast.Node]bool{}
	var visit func(ast.Node)
	visit = func(node ast.Node) {
		if node == nil || selected[node] {
			return
		}
		selected[node] = true
		ast.Inspect(node, func(n ast.Node) bool {
			if _, ok := n.(*ast.SelectorExpr); ok {
				return false
			}
			if id, ok := n.(*ast.Ident); ok {
				visit(symbols[id.Name])
			}
			return true
		})
	}
	visit(symbols["Compose"])
	return selected
}

func goFiles(dir string, set *token.FileSet) ([]*ast.File, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_gen.go") {
			continue
		}
		// 条件编译排除的方法不属于当前插件的方法集。
		match, err := build.Default.MatchFile(dir, name)
		if err != nil {
			return nil, err
		}
		if !match {
			continue
		}
		f, err := parser.ParseFile(set, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

type binding struct {
	declaration
	field, dir, call, receiver string
	inputs, outputs            int
	inputRef                   string
}

func resolveBinding(root, module, field string, d declaration) (binding, error) {
	b := binding{declaration: d, field: field}
	b.dir = map[string]string{"Caps": "provider", "SiteDirectives": "site", "HookListeners": "hook", "EventListeners": "event", "Jobs": "job", "Schedules": "schedule"}[field]
	if b.Method == "" {
		name := d.Name
		if field == "Caps" {
			name = name[strings.LastIndex(name, ".")+1:]
		}
		b.Method = MethodName(name)
	}
	origin := fmt.Sprintf("%s %s 的 %s.%s", field, d.Name, b.dir, b.Method)
	set := token.NewFileSet()
	files, err := goFiles(filepath.Join(root, "app", b.dir), set)
	if err != nil {
		return b, fmt.Errorf("%s: %w", origin, err)
	}
	for _, file := range files {
		for _, node := range file.Decls {
			fn, ok := node.(*ast.FuncDecl)
			if !ok || fn.Name.Name != b.Method {
				continue
			}
			receiver := ""
			if fn.Recv != nil {
				typ := fn.Recv.List[0].Type
				if p, ok := typ.(*ast.StarExpr); ok {
					typ = p.X
				}
				id, ok := typ.(*ast.Ident)
				if !ok || !id.IsExported() {
					continue
				}
				if d.Provider != "" && id.Name != MethodName(d.Provider) {
					continue
				}
				if field == "Caps" || field == "SiteDirectives" {
					receiver = "(&" + b.dir + "." + id.Name + "{})."
				} else {
					b.receiver = b.dir + "." + id.Name
					receiver = b.dir + id.Name + "."
				}
			} else {
				if d.Provider != "" {
					continue
				}
				receiver = b.dir + "."
			}
			if b.call != "" {
				return b, fmt.Errorf("%s 匹配多个实现，请显式指定 Method", origin)
			}
			b.call = receiver + b.Method
			parameters, results := fn.Type.Params, fn.Type.Results
			b.inputs = fieldCount(parameters) - 1
			b.outputs = fieldCount(results) - 1
			valid := b.inputs >= 0 && b.inputs <= 1 && b.outputs >= 0 && b.outputs <= 1
			if valid {
				first, ok := parameters.List[0].Type.(*ast.SelectorExpr)
				last, isIdent := results.List[len(results.List)-1].Type.(*ast.Ident)
				valid = ok && selectorPackage(file, first) == "context" && first.Sel.Name == "Context" && isIdent && last.Name == "error"
				if b.inputs == 1 {
					if len(parameters.List) != 2 {
						return b, fmt.Errorf("%s 必须分别声明上下文和业务参数", origin)
					}
					if input, ok := parameters.List[1].Type.(*ast.SelectorExpr); ok {
						b.inputRef = selectorPackage(file, input) + "." + input.Sel.Name
					}
				}
			}
			if field == "Caps" && valid {
				if err := validateStandardCap(file, fn, d); err != nil {
					return b, err
				}
			}
			switch field {
			case "Jobs":
				valid = valid && b.outputs == 0
				if valid && b.inputs == 1 {
					b.inputRef, err = jobPayload(root, module, set, files, file, parameters.List[1].Type)
					if err != nil {
						return b, fmt.Errorf("%s 业务参数无效: %w", origin, err)
					}
				}
			case "Schedules":
				valid = valid && b.outputs == 0 && b.inputs == 0
			case "HookListeners":
				valid = valid && b.inputs == 1 && b.outputs == 1
			case "EventListeners":
				valid = valid && b.inputs == 1 && b.outputs == 0
			case "SiteDirectives":
				valid = valid && b.outputs == 1
			}
			if !valid {
				return b, fmt.Errorf("%s 签名不符合契约，首参必须为 context.Context，末尾必须返回 error", origin)
			}
			if field == "HookListeners" || field == "EventListeners" {
				if err := b.listenerContract(root, module, file, fn); err != nil {
					return b, fmt.Errorf("%s: %w", origin, err)
				}
			}
		}
	}
	if b.call == "" {
		return b, fmt.Errorf("%s 缺少对应处理器", origin)
	}
	return b, nil
}

// selectorPackage 解析显式别名，避免把其他包中同名的 Context 当作标准上下文。
func selectorPackage(file *ast.File, sel *ast.SelectorExpr) string {
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return ""
	}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		alias := filepath.Base(path)
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		if alias == id.Name {
			return path
		}
	}
	return ""
}

func generateRegistry(root, module, code string) (*GoGenerateResult, error) {
	path := filepath.Join(root, "bootstrap", "register.go")
	source, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// 已有手工装配的插件不能靠目录扫描强行接管，必须有显式的生成绑定调用。
	parsed, err := parser.ParseFile(token.NewFileSet(), path, source, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	count := 0
	ast.Inspect(parsed, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if name, ok := call.Fun.(*ast.Ident); ok && name.Name == "registerGenerated" {
				count++
			}
		}
		return true
	})
	if count == 0 {
		return nil, nil
	}
	if count != 1 {
		return nil, fmt.Errorf("%s 只能调用一次 registerGenerated", path)
	}
	constants := map[string]string{}
	decls, err := declarations(root, constants)
	if err != nil {
		return nil, err
	}
	if err := resolveServiceCaps(code, decls); err != nil {
		return nil, err
	}
	imports := map[string]string{"plugin": "github.com/zane-xin/sparq-protocol/plugin"}
	var handlers, providers, helpers, beforeCompose, afterCompose strings.Builder
	var caps []binding
	instances, err := instanceProviders(root, constants)
	if err != nil {
		return nil, err
	}
	var used []*instanceProvider
	var bound []GoGenerateResult
	// 每个站点 Provider 只对外暴露一个取数入口。组合前注入，让 Compose 校验指令时能看到该 Cap。
	providersWithData := map[string]bool{}
	for _, directive := range decls["SiteDirectives"] {
		if directive.Provider == "" {
			return nil, fmt.Errorf("模板指令 %s 缺少 Provider", directive.Name)
		}
		if !providersWithData[directive.Provider] {
			providersWithData[directive.Provider] = true
			fmt.Fprintf(&beforeCompose, "base.Caps=append(base.Caps, plugin.Cap{Name:%q,Provider:%q})\n", site.DataResolveCapability, directive.Provider)
		}
	}
	var jobRefs, hookRefs, eventRefs strings.Builder
	jobs := map[string]int{}
	receivers := map[string]string{}
	var methods = map[string]bool{}
	for _, field := range []string{"Jobs", "Schedules", "EventListeners", "HookListeners", "Caps", "SiteDirectives"} {
		for _, d := range decls[field] {
			if field == "Schedules" && d.Job != "" {
				n, exists := jobs[d.Job]
				if !exists || n != 0 {
					return nil, fmt.Errorf("计划 %s 只能投递本插件已声明的无参数 Job %s", d.Name, d.Job)
				}
				continue
			}
			if field == "Caps" && d.Name == string(site.DataResolveCapability) && providersWithData[d.Provider] {
				return nil, fmt.Errorf("Provider %s 的 %s 已由数据指令生成，不能重复声明", d.Provider, d.Name)
			}
			if field == "Caps" || field == "SiteDirectives" {
				if receiver := instances[d.Provider]; receiver != nil {
					if err := receiver.bind(field, d); err != nil {
						return nil, err
					}
					if !slices.Contains(used, receiver) {
						used = append(used, receiver)
					}
					continue
				}
				// 转发器由平台提供固定协议实现，业务插件只负责在当前实例上构造并注册它。
				if field == "Caps" && d.Name == "schema.runtime.execute" {
					continue
				}
			}
			b, err := resolveBinding(root, module, field, d)
			if err != nil {
				return nil, err
			}
			if b.receiver != "" {
				receivers[b.receiver] = b.dir
			}
			if methods[b.call] {
				return nil, fmt.Errorf("%s %s 重复绑定方法 %s", field, d.Name, b.call)
			}
			methods[b.call] = true
			imports["context"] = "context"
			imports[b.dir] = module + "/app/" + b.dir
			if field == "Caps" || field == "SiteDirectives" {
				caps = append(caps, b)
				continue
			}
			switch field {
			case "HookListeners", "EventListeners":
				if err := b.compareDefinition(code, decls); err != nil {
					return nil, err
				}
				if field == "HookListeners" {
					fmt.Fprintf(&hookRefs, "case %q: item.Input.Ref=%q;item.Input.Version=%q;item.Patch.Ref=%q;item.Patch.Version=%q\n", b.Name, b.Input.Ref, b.Input.Version, b.Patch.Ref, b.Patch.Version)
				} else if b.Payload.Ref != "" {
					fmt.Fprintf(&eventRefs, "case %q: item.Payload.Ref=%q;item.Payload.Version=%q\n", b.Name, b.Payload.Ref, b.Payload.Version)
				}
			case "Jobs":
				jobs[d.Name] = b.inputs
				if b.inputs == 1 {
					fmt.Fprintf(&jobRefs, "case %q: composed.Jobs[i].Payload.Ref=%q;composed.Jobs[i].Payload.Version=\"v1\"\n", b.Name, b.inputRef)
				}
			}
			renderHandler(&handlers, b, imports)
		}
	}
	for _, p := range used {
		file, err := p.generate(module)
		if err != nil {
			return nil, err
		}
		bound = append(bound, file)
	}
	if jobRefs.Len() > 0 {
		fmt.Fprintf(&afterCompose, "// 按业务方法签名补入有参数的任务，定时投递只允许选择无业务参数任务。\nfor i:=range composed.Jobs{switch composed.Jobs[i].Name{\n%s}}\n", jobRefs.String())
	}
	for _, refs := range []struct{ field, cases string }{{"HookListeners", hookRefs.String()}, {"EventListeners", eventRefs.String()}} {
		if refs.cases != "" {
			fmt.Fprintf(&afterCompose, "// 精确监听公开方法接收的契约，供宿主绑定时与定义方核对。\nfor i:=range composed.%[1]s{item:=&composed.%[1]s[i];switch item.Name{\n%[2]s}}\n", refs.field, refs.cases)
		}
	}
	imports["pluginmanifest"] = module + "/manifest"
	if len(caps) > 0 {
		renderProviders(&providers, caps, imports)
	}
	if imports["json"] != "" {
		imports["jsontext"] = "encoding/json/jsontext"
		helpers.WriteString(`
// 通过静态方法签名推导请求类型，避免在运行时扫描方法或维护第二份字段清单。
func decodeInput[T any,R any](ctx context.Context, raw jsontext.Value, call func(context.Context,T)(R,error))(R,error){
 var input T
 if err:=json.Unmarshal(raw,&input);err!=nil{var zero R;return zero,err}
 return call(ctx,input)
}
func decodeAction[T any](ctx context.Context, raw jsontext.Value, call func(context.Context,T)error)error{
 var input T
 if err:=json.Unmarshal(raw,&input);err!=nil{return err}
 return call(ctx,input)
}
`)
	}
	ordered, err := receiverParams(root, module, receivers, len(used) > 0)
	if err != nil {
		return nil, err
	}
	var params, guards strings.Builder
	for _, key := range ordered {
		name := strings.Replace(key, ".", "", 1)
		imports["fmt"] = "fmt"
		fmt.Fprintf(&params, ", %s *%s", name, key)
		fmt.Fprintf(&guards, "if %s==nil{return fmt.Errorf(%q)}\n", name, "未装配处理器 *"+key)
	}
	var output strings.Builder
	output.WriteString("// Code generated by sparq-tool manifest generate. DO NOT EDIT.\npackage bootstrap\nimport (\n")
	var names []string
	for name := range imports {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		alias := name
		if filepath.Base(imports[name]) == name {
			alias = ""
		}
		fmt.Fprintf(&output, "%s %q\n", alias, imports[name])
	}
	output.WriteString(")\n\n")
	output.WriteString("// ComposeManifest 将从绑定推导的能力与契约合入插件的业务声明。\n")
	output.WriteString("func ComposeManifest(base plugin.Manifest) (plugin.Manifest,error){\n")
	output.WriteString(beforeCompose.String())
	if afterCompose.Len() == 0 {
		output.WriteString("return pluginmanifest.Compose(base)\n")
	} else {
		output.WriteString("composed,err:=pluginmanifest.Compose(base); if err!=nil{return plugin.Manifest{},err}\n")
		output.WriteString(afterCompose.String())
		output.WriteString("return composed,nil\n")
	}
	output.WriteString("}\n\n// registerGenerated 按清单显式绑定，宿主按实例统一管理解绑。\n")
	if len(used) > 0 {
		fmt.Fprintf(&output, "func registerGenerated(runtime plugin.Runtime%s, providers ...plugin.Provider)error{\n", params.String())
	} else {
		fmt.Fprintf(&output, "func registerGenerated(runtime plugin.Runtime, declaration plugin.Manifest%s)error{\n", params.String())
	}
	output.WriteString(guards.String())
	if len(used) > 0 {
		output.WriteString("for _,p:=range providers{if err:=runtime.Registrar().RegisterProvider(p);err!=nil{return err}}\n")
	}
	if handlers.Len() != 0 {
		output.WriteString("deps,err:=plugin.Inject[struct{Handlers plugin.Handlers}](runtime);if err!=nil{return err}\n")
		output.WriteString(handlers.String())
	}
	if len(caps) > 0 {
		ids := []string{}
		for _, b := range caps {
			if !slices.Contains(ids, b.Provider) {
				ids = append(ids, b.Provider)
			}
		}
		for _, id := range ids {
			source := "declaration.Caps"
			if len(used) > 0 {
				source = "pluginmanifest.Caps"
			}
			fmt.Fprintf(&output, "if err:=runtime.Registrar().RegisterProvider(generatedProvider{id:%q,caps:%s});err!=nil{return err}\n", id, source)
		}
	}
	output.WriteString("return nil\n}\n")
	output.WriteString(providers.String())
	output.WriteString(helpers.String())
	body, err := format.Source([]byte(output.String()))
	if err != nil {
		return nil, fmt.Errorf("格式化注册表失败: %w", err)
	}
	return &GoGenerateResult{Output: filepath.Join(root, "bootstrap", "registry_gen.go"), Content: body, Providers: bound}, nil
}

func renderHandler(out *strings.Builder, b binding, imports map[string]string) {
	var method, handler string
	switch b.field {
	case "Jobs":
		method = "HandleJob"
		imports["jsontext"] = "encoding/json/jsontext"
		call := b.call + "(ctx)"
		if b.inputs == 1 {
			imports["json"] = "encoding/json/v2"
			call = "decodeAction(ctx,raw," + b.call + ")"
		}
		handler = "func(ctx context.Context,raw jsontext.Value)error{return " + call + "}"
	case "Schedules":
		method = "HandleSchedule"
		imports["scheduler"] = "github.com/zane-xin/sparq/scheduler"
		handler = "func(ctx context.Context,run plugin.ScheduleRun)error{return " + b.call + "(scheduler.WithRun(ctx,scheduler.Run(run)))}"
	case "HookListeners":
		method = "HandleHook"
		imports["wirehooks"] = "github.com/zane-xin/sparq-protocol/hooks"
		imports["json"] = "encoding/json/v2"
		handler = fmt.Sprintf(`func(ctx context.Context,in wirehooks.Invocation)(wirehooks.Result,error){
 result,err:=decodeInput(ctx,in.Input,%s);if err!=nil{return wirehooks.Result{},err}
 wire:=wirehooks.Result{Decision:result.Decision,Rejection:(*wirehooks.Rejection)(result.Rejection)}
 if result.Patch!=nil{wire.Patch,err=json.Marshal(*result.Patch)}
 return wire,err
}`, b.call)
	case "EventListeners":
		method = "HandleEvent"
		imports["wireevents"] = "github.com/zane-xin/sparq-protocol/events"
		imports["events"] = "github.com/zane-xin/sparq/events"
		call := b.call + "(ctx,envelope)"
		if !strings.ContainsAny(b.Event, "*#") {
			imports["json"] = "encoding/json/v2"
			call = "decodeAction(ctx,envelope.Payload," + b.call + ")"
		}
		handler = fmt.Sprintf(`func(ctx context.Context,msg wireevents.Envelope)error{
 envelope:=events.Envelope{ID:msg.ID,Name:events.Name(msg.Name),Source:msg.Source,Plugin:string(msg.Plugin),Provider:string(msg.Provider),InstanceID:string(msg.InstanceID),SchemaVersion:msg.SchemaVersion,CorrelationID:msg.CorrelationID,CausationID:msg.CausationID,Payload:msg.Payload,Metadata:events.Metadata(msg.Metadata),PublishedAt:msg.PublishedAt}
 ctx=events.WithEnvelope(ctx,envelope)
 return %s
}`, call)
	}
	fmt.Fprintf(out, "if err:=deps.Handlers.%s(%q,%s);err!=nil{return err}\n", method, b.Name, handler)
}

func renderProviders(out *strings.Builder, caps []binding, imports map[string]string) {
	for _, name := range []string{"sdk", "protocol", "capability"} {
		imports[name] = "github.com/zane-xin/sparq-protocol/" + name
	}
	imports["fmt"] = "fmt"
	out.WriteString(`
type generatedProvider struct{id protocol.ProviderID; caps []plugin.Cap}
func (p generatedProvider) ID()protocol.ProviderID{return p.id}
func (p generatedProvider) Caps()[]capability.Definition{
 var defs []capability.Definition
 for _,c:=range p.caps{
`)
	for _, b := range caps {
		renderServiceCap(out, b.declaration, "c")
	}
	out.WriteString(`if c.Provider==p.id{defs=append(defs,c.Definition())}}
 return defs
}
func (p generatedProvider) Handle(ctx context.Context,req sdk.Request)(sdk.Response,error){
 switch {
`)
	for _, b := range caps {
		if b.field != "Caps" {
			continue
		}
		fmt.Fprintf(out, "case p.id==%q && req.Capability==%q:\n", b.Provider, b.Name)
		call := b.call + "(ctx)"
		if b.inputs == 1 {
			imports["json"] = "encoding/json/v2"
			helper := "decodeInput"
			if b.outputs == 0 {
				helper = "decodeAction"
			}
			call = helper + "(ctx,req.Input," + b.call + ")"
		}
		if b.outputs == 0 {
			fmt.Fprintf(out, "return sdk.Response{},%s\n", call)
		} else {
			fmt.Fprintf(out, "result,err:=%s;if err!=nil{return sdk.Response{},err};return sdk.NewResponse(result)\n", call)
		}
	}
	directives := false
	for _, b := range caps {
		if b.field != "SiteDirectives" {
			continue
		}
		if !directives {
			directives = true
			imports["json"] = "encoding/json/v2"
			imports["protocolsite"] = "github.com/zane-xin/sparq-protocol/site"
			out.WriteString(`case req.Capability==protocolsite.DataResolveCapability:
 var input protocolsite.DataDirectiveInput
 if err:=json.Unmarshal(req.Input,&input);err!=nil{return sdk.Response{},err}
 if err:=protocolsite.ValidateDataDirectiveInput(input);err!=nil{return sdk.Response{},err}
 var output protocolsite.DataDirectiveOutput
 switch{
`)
		}
		fmt.Fprintf(out, "case p.id==%q && input.Directive==%q && input.Version==%q:\n", b.Provider, b.Name, b.Version)
		call := b.call + "(ctx)"
		if b.inputs == 1 {
			out.WriteString("raw,err:=json.Marshal(input.Params);if err!=nil{return sdk.Response{},err}\n")
			call = "decodeInput(ctx,raw," + b.call + ")"
		}
		fmt.Fprintf(out, "result,err:=%s;if err!=nil{return sdk.Response{},err}\n", call)
		out.WriteString(`encoded,err:=json.Marshal(result);if err!=nil{return sdk.Response{},err}
 if encoded[0]=='['{if err:=json.Unmarshal(encoded,&output.Items);err!=nil{return sdk.Response{},err}}else{output.Value=encoded}
`)
	}
	if directives {
		out.WriteString(`default:return sdk.Response{},fmt.Errorf("未知模板指令 %s@%s",input.Directive,input.Version)
 }
 if err:=protocolsite.ValidateDataDirectiveOutput(output);err!=nil{return sdk.Response{},err}
 return sdk.NewResponse(output)
`)
	}
	out.WriteString(`}
 return sdk.Response{},fmt.Errorf("Provider %s 未声明能力 %s",p.id,req.Capability)
}
`)
}
