package manifest

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zane-xin/sparq-protocol/contracts/notify"
	"github.com/zane-xin/sparq-protocol/contracts/schema"
	"github.com/zane-xin/sparq-protocol/site"
	"github.com/zane-xin/sparq/schema/contract"
)

// 使用声明本身引用的协议常量。名称来自 Protocol，不能从 Go 标识符猜测线上的 Cap。
func staticString(file *ast.File, expr ast.Expr, constants map[string]string) string {
	switch n := expr.(type) {
	case *ast.BasicLit:
		text, _ := strconv.Unquote(n.Value)
		return text
	case *ast.Ident:
		return constants[n.Name]
	case *ast.CallExpr:
		if len(n.Args) == 1 {
			return staticString(file, n.Args[0], constants)
		}
	case *ast.SelectorExpr:
		pkg := selectorPackage(file, n)
		if strings.HasSuffix(pkg, "/manifest") {
			return constants[n.Sel.Name]
		}
		switch pkg + "." + n.Sel.Name {
		case "github.com/zane-xin/sparq/schema/contract.ResourceEventContractVersion":
			return contract.ResourceEventContractVersion
		case "github.com/zane-xin/sparq/schema/contract.ResourceCreatedEvent":
			return contract.ResourceCreatedEvent
		case "github.com/zane-xin/sparq/schema/contract.ResourceUpdatedEvent":
			return contract.ResourceUpdatedEvent
		case "github.com/zane-xin/sparq/schema/contract.ResourceDeletedEvent":
			return contract.ResourceDeletedEvent
		case "github.com/zane-xin/sparq/schema/contract.ResourceRestoredEvent":
			return contract.ResourceRestoredEvent
		case "github.com/zane-xin/sparq/schema/contract.ResourcePurgedEvent":
			return contract.ResourcePurgedEvent
		case "github.com/zane-xin/sparq-protocol/contracts/schema.CapabilityRuntimeExecute":
			return schema.CapabilityRuntimeExecute
		case "github.com/zane-xin/sparq-protocol/contracts/schema.CapabilityDesignValidate":
			return schema.CapabilityDesignValidate
		case "github.com/zane-xin/sparq-protocol/contracts/notify.CapabilityDeliveryDispatch":
			return notify.CapabilityDeliveryDispatch
		case "github.com/zane-xin/sparq-protocol/site.ResolveCapability":
			return string(site.ResolveCapability)
		case "github.com/zane-xin/sparq-protocol/site.SitemapListCapability":
			return string(site.SitemapListCapability)
		case "github.com/zane-xin/sparq-protocol/site.DataResolveCapability":
			return string(site.DataResolveCapability)
		}
		if value, ok := serviceNames[pkg+"."+n.Sel.Name]; ok {
			return value
		}
		return constants[pkg+"."+n.Sel.Name]
	}
	return ""
}

func collectConstants(files []*ast.File, constants map[string]string, prefix string) {
	for _, file := range files {
		for _, node := range file.Decls {
			gen, ok := node.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				v := spec.(*ast.ValueSpec)
				for i, value := range v.Values {
					if i < len(v.Names) {
						constants[prefix+v.Names[i].Name] = staticString(file, value, constants)
					}
				}
			}
		}
	}
}

// 已有实例的构造函数仍由 bootstrap 调用。绑定只读取 ID 的静态返回值，保留数据库、服务和锁等实例状态。
type instanceProvider struct {
	dir, pkg, receiver, id string
	methods                map[string]*ast.FuncDecl
	files                  map[string]*ast.File
	caps, directives       []declaration
}

func instanceProviders(root string, constants map[string]string) (map[string]*instanceProvider, error) {
	providers := map[string]*instanceProvider{}
	dir := filepath.Join(root, "app")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return providers, nil
	}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules" {
			return filepath.SkipDir
		}
		files, err := goFiles(path, token.NewFileSet())
		if err != nil {
			return err
		}
		local := map[string]string{}
		for name, value := range constants {
			local[name] = value
		}
		collectConstants(files, local, "")
		byType := map[string]*instanceProvider{}
		for _, file := range files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv == nil {
					continue
				}
				receiver := fn.Recv.List[0].Type
				_, ptr := receiver.(*ast.StarExpr)
				if ptr {
					receiver = receiver.(*ast.StarExpr).X
				}
				name, ok := receiver.(*ast.Ident)
				if !ok {
					continue
				}
				p := byType[name.Name]
				if p == nil {
					p = &instanceProvider{dir: path, pkg: file.Name.Name, receiver: name.Name, methods: map[string]*ast.FuncDecl{}, files: map[string]*ast.File{}}
					byType[name.Name] = p
				}
				if fn.Name.Name == "ID" && fn.Body != nil && len(fn.Body.List) == 1 && fieldCount(fn.Type.Results) == 1 && fieldCount(fn.Type.Params) == 0 {
					kind, ok := fn.Type.Results.List[0].Type.(*ast.SelectorExpr)
					if !ok || kind.Sel.Name != "ProviderID" || selectorPackage(file, kind) != "github.com/zane-xin/sparq-protocol/protocol" {
						continue
					}
					if result, ok := fn.Body.List[0].(*ast.ReturnStmt); ok && len(result.Results) == 1 {
						p.id = staticString(file, result.Results[0], local)
						if ptr {
							p.receiver = "*" + name.Name
						}
					}
				}
				if p.methods[fn.Name.Name] != nil {
					return fmt.Errorf("%s.%s 重复声明", name.Name, fn.Name.Name)
				}
				p.methods[fn.Name.Name] = fn
				p.files[fn.Name.Name] = file
			}
		}
		for _, p := range byType {
			if p.id == "" {
				continue
			}
			if old := providers[p.id]; old != nil {
				return fmt.Errorf("Provider %s 重复，见 %s 和 %s", p.id, old.dir, path)
			}
			providers[p.id] = p
		}
		return nil
	})
	return providers, err
}

func (p *instanceProvider) bind(field string, d declaration) error {
	if d.Method == "" {
		name := d.Name
		if field == "Caps" {
			name = name[strings.LastIndex(name, ".")+1:]
		}
		d.Method = MethodName(name)
	}
	fn := p.methods[d.Method]
	invalid := fmt.Errorf("%s %s 的 Provider %s 缺少符合签名的 %s.%s，首参应为 context.Context，最后返回 error", field, d.Name, p.id, p.receiver, d.Method)
	if fn == nil || fieldCount(fn.Type.Params) < 1 || fieldCount(fn.Type.Params) > 2 || fieldCount(fn.Type.Params) != len(fn.Type.Params.List) || fieldCount(fn.Type.Results) < 1 || fieldCount(fn.Type.Results) > 2 || fieldCount(fn.Type.Results) != len(fn.Type.Results.List) || field == "SiteDirectives" && fieldCount(fn.Type.Results) != 2 {
		return invalid
	}
	ctx, ok := fn.Type.Params.List[0].Type.(*ast.SelectorExpr)
	last, isError := fn.Type.Results.List[len(fn.Type.Results.List)-1].Type.(*ast.Ident)
	if !ok || selectorPackage(p.files[d.Method], ctx) != "context" || ctx.Sel.Name != "Context" || !isError || last.Name != "error" {
		return invalid
	}
	for _, other := range append(p.caps, p.directives...) {
		if other.Method == d.Method {
			return fmt.Errorf("Provider %s 的 %s 绑定了 %s 和 %s", p.id, d.Method, other.Name, d.Name)
		}
	}
	if field == "Caps" {
		if err := validateStandardCap(p.files[d.Method], fn, d); err != nil {
			return err
		}
		p.caps = append(p.caps, d)
	} else {
		p.directives = append(p.directives, d)
	}
	return nil
}

// 方法与有状态的接收类型必须在同一 Go 包生成。注册文件仅取得实例，不另行构造业务依赖。
func (p *instanceProvider) generate(module string) (GoGenerateResult, error) {
	var out strings.Builder
	var call, action, params, convert bool
	method := MethodName(strings.TrimPrefix(p.receiver, "*"))
	fmt.Fprintf(&out, `// Code generated by sparq-tool manifest generate. DO NOT EDIT.
package %s
import (
 "context"
 "errors"
 "encoding/json/v2"

 "github.com/zane-xin/sparq-protocol/capability"
 "github.com/zane-xin/sparq-protocol/sdk"
`, p.pkg)
	if len(p.caps) > 0 {
		fmt.Fprintf(&out, "pluginmanifest %q\n", module+"/manifest")
	}
	if len(p.directives) > 0 {
		out.WriteString("protocolsite \"github.com/zane-xin/sparq-protocol/site\"\n")
	}
	fmt.Fprintf(&out, `)
 
// Caps 与本次注册共用清单中的权限和请求契约。
func(p %s) Caps()[]capability.Definition{
 var result []capability.Definition
`, p.receiver)
	if len(p.caps) > 0 {
		out.WriteString("for _,item:=range pluginmanifest.Caps{\n")
		for _, d := range p.caps {
			renderServiceCap(&out, d, "item")
		}
		out.WriteString(`if item.Provider==p.ID(){result=append(result,item.Definition())}}
`)
	}
	if len(p.directives) > 0 {
		out.WriteString("result=append(result,capability.Definition{Name:protocolsite.DataResolveCapability})\n")
	}
	fmt.Fprintf(&out, `return result
}
// Handle 将请求交给当前实例，保留领域方法产生的协议错误。
func(p %s)Handle(ctx context.Context,req sdk.Request)(sdk.Response,error){
 switch req.Capability{
`, p.receiver)
	for _, d := range p.caps {
		fn := p.methods[d.Method]
		fmt.Fprintf(&out, "case %q:\n", d.Name)
		switch {
		case len(fn.Type.Params.List) == 2 && len(fn.Type.Results.List) == 2:
			call = true
			fmt.Fprintf(&out, "return call%s(ctx,req,p.%s)\n", method, d.Method)
		case len(fn.Type.Params.List) == 2:
			action = true
			fmt.Fprintf(&out, "return invoke%s(ctx,req,p.%s)\n", method, d.Method)
		case len(fn.Type.Results.List) == 2:
			fmt.Fprintf(&out, "value,err:=p.%s(ctx);if err!=nil{return providerError(err),nil};return sdk.NewResponse(value)\n", d.Method)
		default:
			fmt.Fprintf(&out, "if err:=p.%s(ctx);err!=nil{return providerError(err),nil};return sdk.Response{},nil\n", d.Method)
		}
	}
	if len(p.directives) > 0 {
		out.WriteString(`case protocolsite.DataResolveCapability:
 var in protocolsite.DataDirectiveInput
 if len(req.Input)>protocolsite.MaxDataDirectiveInputBytes||json.Unmarshal(req.Input,&in)!=nil||protocolsite.ValidateDataDirectiveInput(in)!=nil{
  return sdk.ErrorResponse(sdk.NewError(sdk.ErrorInvalidArgument,"无效的模板指令请求")),nil
 }
 var result protocolsite.DataDirectiveOutput
 var err error
 switch{
`)
		for _, d := range p.directives {
			fmt.Fprintf(&out, "case in.Directive==%q && in.Version==%q:\n", d.Name, d.Version)
			fn := p.methods[d.Method]
			if len(fn.Type.Params.List) == 1 {
				convert = true
				fmt.Fprintf(&out, "value,e:=p.%s(ctx);result,err=directiveResult(value,e)\n", d.Method)
			} else if typeName(p.files[d.Method], fn.Type.Params.List[1].Type) == "github.com/zane-xin/sparq-protocol/site.DataDirectiveInput" {
				fmt.Fprintf(&out, "result,err=p.%s(ctx,in)\n", d.Method)
			} else {
				params = true
				fmt.Fprintf(&out, "result,err=callDirective(ctx,in,p.%s)\n", d.Method)
			}
		}
		out.WriteString(`default:return sdk.ErrorResponse(sdk.NewError(sdk.ErrorInvalidArgument,"unsupported directive version or name: "+in.Directive+"@"+in.Version)),nil
 }
 if err!=nil{return providerError(err),nil}
 if err:=protocolsite.ValidateDataDirectiveOutput(result);err!=nil{return sdk.ErrorResponse(sdk.InternalError(err)),nil}
 return sdk.NewResponse(result)
`)
	}
	out.WriteString(`}
 return sdk.ErrorResponse(sdk.NewError(sdk.ErrorNotFound,"未声明的能力 "+string(req.Capability))),nil
}
func providerError(err error)sdk.Response{
 var typed *sdk.Error
 if errors.As(err,&typed){
  if typed==err{return sdk.ErrorResponse(typed)}
  return sdk.ErrorResponse(sdk.NewError(typed.Code,err.Error()))
 }
 return sdk.ErrorResponse(sdk.InternalError(err))
}
`)
	if call {
		fmt.Fprintf(&out, `func call%s[T,R any](ctx context.Context,req sdk.Request,fn func(context.Context,T)(R,error))(sdk.Response,error){
 var input T
 if len(req.Input)>0{
  if err:=json.Unmarshal(req.Input,&input,json.RejectUnknownMembers(true));err!=nil{return sdk.ErrorResponse(sdk.NewError(sdk.ErrorInvalidArgument,"参数格式不符合能力契约")),nil}
 }
 result,err:=fn(ctx,input)
 if err!=nil{return providerError(err),nil}
 return sdk.NewResponse(result)
}
`, method)
	}
	if action {
		fmt.Fprintf(&out, `func invoke%s[T any](ctx context.Context,req sdk.Request,fn func(context.Context,T)error)(sdk.Response,error){
 var input T
 if err:=json.Unmarshal(req.Input,&input,json.RejectUnknownMembers(true));err!=nil{return sdk.ErrorResponse(sdk.NewError(sdk.ErrorInvalidArgument,"参数格式不符合能力契约")),nil}
 if err:=fn(ctx,input);err!=nil{return providerError(err),nil}
 return sdk.Response{},nil
}
`, method)
	}
	if params {
		out.WriteString(`
func callDirective[T,R any](ctx context.Context,in protocolsite.DataDirectiveInput,fn func(context.Context,T)(R,error))(protocolsite.DataDirectiveOutput,error){
 raw,err:=json.Marshal(in.Params)
 if err!=nil{return protocolsite.DataDirectiveOutput{},err}
 var input T
 if err:=json.Unmarshal(raw,&input,json.RejectUnknownMembers(true));err!=nil{return protocolsite.DataDirectiveOutput{},sdk.NewError(sdk.ErrorInvalidArgument,"无效的指令参数")}
 return directiveResult(fn(ctx,input))
}
`)
	}
	if convert || params {
		out.WriteString(`
func directiveResult(value any,err error)(protocolsite.DataDirectiveOutput,error){
 var result protocolsite.DataDirectiveOutput
 if err!=nil{return result,err}
 raw,err:=json.Marshal(value)
 if err!=nil{return result,err}
 if raw[0]=='['{err=json.Unmarshal(raw,&result.Items)}else{result.Value=raw}
 return result,err
}
`)
	}
	source := out.String()
	if !call && !action && len(p.directives) == 0 {
		source = strings.Replace(source, `"encoding/json/v2"`, "", 1)
	}
	src, err := format.Source([]byte(source))
	if err != nil {
		return GoGenerateResult{}, err
	}
	return GoGenerateResult{Output: filepath.Join(p.dir, "registry_gen.go"), Content: src}, nil
}

func typeName(file *ast.File, expr ast.Expr) string {
	if id, ok := expr.(*ast.SelectorExpr); ok {
		return selectorPackage(file, id) + "." + id.Sel.Name
	}
	return ""
}

// 标准能力复用 Protocol 的成对类型，不能只因字段恰好相同而接受插件的自定义副本。
func validateStandardCap(file *ast.File, fn *ast.FuncDecl, d declaration) error {
	if err := validateServiceTypes(file, fn, d); err != nil {
		return err
	}
	var pkg, input, output string
	switch d.Name {
	case schema.CapabilityDesignValidate:
		pkg, input, output = "contracts/schema", "DesignValidateInput", "DesignValidateOutput"
	case string(site.ResolveCapability):
		pkg, input, output = "site", "ResolveInput", "ResolveOutput"
	case string(site.SitemapListCapability):
		pkg, input, output = "site", "SitemapListInput", "SitemapListOutput"
	case notify.CapabilityDeliveryDispatch:
		pkg, input, output = "contracts/notify", "DeliveryRequest", "DeliveryResult"
	default:
		return nil
	}
	pkg = "github.com/zane-xin/sparq-protocol/" + pkg + "."
	if len(fn.Type.Params.List) != 2 || len(fn.Type.Results.List) != 2 || typeName(file, fn.Type.Params.List[1].Type) != pkg+input || typeName(file, fn.Type.Results.List[0].Type) != pkg+output {
		return fmt.Errorf("Provider %s 的 %s 方法 %s 必须使用协议类型 %s 和 %s", d.Provider, d.Name, fn.Name.Name, input, output)
	}
	return nil
}
