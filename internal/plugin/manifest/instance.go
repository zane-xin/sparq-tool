package manifest

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"

	"github.com/zane-xin/sparq-protocol/plugin"
)

// 生成绑定之前，registerGenerated 可能还不存在。只解析当前装配所需的包和方法集，
// 不要求整个插件已能编译，也不在检查生命周期时执行 Register。
type bootstrapTypes struct {
	set      *token.FileSet
	info     types.Info
	register *ast.FuncDecl
}

type sourceImporter struct {
	set          *token.FileSet
	root, module string
	packages     map[string]*types.Package
}

func (b *sourceImporter) Import(path string) (*types.Package, error) {
	if pkg, known := b.packages[path]; known {
		if pkg == nil {
			return nil, fmt.Errorf("导入 %s 时遇到循环引用", path)
		}
		return pkg, nil
	}
	if path == "context" {
		pkg, err := importer.Default().Import(path)
		if err != nil {
			return nil, err
		}
		b.packages[path] = pkg
		return pkg, nil
	}
	// 仅跟踪插件模块内的类型引用，例如指向 contract 包的参数别名。
	if b.module != "" && strings.HasPrefix(path, b.module+"/") {
		rel := strings.TrimPrefix(path, b.module+"/")
		if !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("无效的插件包 %s", path)
		}
		files, err := goFiles(filepath.Join(b.root, rel), b.set)
		if err != nil {
			return nil, err
		}
		b.packages[path] = nil
		config := types.Config{IgnoreFuncBodies: true, Importer: b, Error: func(error) {}}
		pkg, _ := config.Check(path, b.set, files, nil)
		b.packages[path] = pkg
		return pkg, nil
	}
	return nil, fmt.Errorf("包 %s 不参与类型推导", path)
}

func inspectBootstrap(root string) (*bootstrapTypes, error) {
	b := &bootstrapTypes{set: token.NewFileSet(), info: types.Info{Types: map[ast.Expr]types.TypeAndValue{}}}
	module, _ := readGoModulePath(filepath.Join(root, "go.mod"))
	source := &sourceImporter{set: b.set, root: root, module: module, packages: map[string]*types.Package{}}
	// 未完成的绑定和无关依赖可能使类型检查部分失败。只采信能确定的具体类型，无法推导时拒绝生成。
	config := types.Config{Importer: source, Error: func(error) {}}
	files, err := goFiles(filepath.Join(root, "bootstrap"), b.set)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "Register" && fn.Recv == nil {
				if b.register != nil {
					return nil, fmt.Errorf("bootstrap 中有多个 Register，无法确定插件实例")
				}
				b.register = fn
			}
		}
	}
	if b.register == nil || b.register.Body == nil {
		return nil, fmt.Errorf("bootstrap 缺少实例装配入口 Register")
	}
	_, _ = config.Check("bootstrap", b.set, files, &b.info)
	return b, nil
}

// ValidateOperations 核对 Register 各个成功返回分支的实际方法集，保留指针接收器与嵌入方法的 Go 语义。
func ValidateOperations(root string, value plugin.Manifest) error {
	if len(value.Lifecycle.Operations) == 0 {
		return nil
	}
	b, err := inspectBootstrap(root)
	if err != nil {
		return fmt.Errorf("插件 %s 校验阶段 %v: %w", value.Code, value.Lifecycle.Operations, err)
	}
	var returns []*ast.ReturnStmt
	ast.Inspect(b.register.Body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			if len(n.Results) == 2 && isNil(n.Results[0]) && !isNil(n.Results[1]) {
				return false
			}
			returns = append(returns, n)
		}
		return true
	})
	if len(returns) == 0 {
		return fmt.Errorf("插件 %s 声明阶段 %v，Register 未返回可校验的实例", value.Code, value.Lifecycle.Operations)
	}
	for _, ret := range returns {
		var instance types.Type
		if len(ret.Results) > 0 {
			instance = b.info.TypeOf(ret.Results[0])
			if tuple, ok := instance.(*types.Tuple); ok && tuple.Len() > 0 {
				instance = tuple.At(0).Type()
			}
		}
		for _, phase := range value.Lifecycle.Operations {
			method := MethodName(string(phase))
			if !implementsPhase(instance, method) {
				return fmt.Errorf("%s 插件 %s 声明阶段 %s，Register 返回的实例 %v 未能确认实现 %s(context.Context) error", b.set.Position(ret.Pos()), value.Code, phase, instance, method)
			}
		}
	}
	return nil
}

func isNil(expr ast.Expr) bool {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	return ok && id.Name == "nil"
}

func implementsPhase(instance types.Type, method string) bool {
	if instance == nil || types.IsInterface(instance) {
		return false
	}
	obj, _, _ := types.LookupFieldOrMethod(instance, false, nil, method)
	fn, ok := obj.(*types.Func)
	if !ok {
		return false
	}
	sig := fn.Signature()
	return sig.Params().Len() == 1 && sig.Results().Len() == 1 &&
		types.TypeString(types.Unalias(sig.Params().At(0).Type()), nil) == "context.Context" &&
		types.Identical(sig.Results().At(0).Type(), types.Universe.Lookup("error").Type())
}

// receiverParams 仅接受由 Register 显式传入的处理器。按传入顺序保留强类型参数，
// 多个方法复用同一个接收器，避免为每次任务或监听调用重新构造空对象。
func receiverParams(root, module string, receivers map[string]string, providers bool) ([]string, error) {
	if len(receivers) == 0 {
		return nil, nil
	}
	imports := map[string]string{}
	for _, dir := range receivers {
		imports[module+"/app/"+dir] = dir
	}
	b, err := inspectBootstrap(root)
	if err != nil {
		return nil, err
	}
	var args []ast.Expr
	ast.Inspect(b.register.Body, func(n ast.Node) bool {
		if _, nested := n.(*ast.FuncLit); nested {
			return false
		}
		if call, ok := n.(*ast.CallExpr); ok {
			if name, ok := call.Fun.(*ast.Ident); ok && name.Name == "registerGenerated" {
				args = call.Args
			}
		}
		return true
	})
	offset := 2
	if providers {
		offset = 1
	}
	var params []string
	seen := map[string]bool{}
	for i := offset; i < len(args) && i < offset+len(receivers); i++ {
		arg := b.info.TypeOf(args[i])
		if call, ok := ast.Unparen(args[i]).(*ast.CallExpr); ok && len(call.Args) == 1 && isNil(call.Args[0]) && b.info.Types[call.Fun].IsType() {
			break
		}
		if arg == nil {
			break
		}
		ptr, ok := types.Unalias(arg).(*types.Pointer)
		if !ok {
			break
		}
		receiver, ok := types.Unalias(ptr.Elem()).(*types.Named)
		if !ok || receiver.Obj().Pkg() == nil {
			break
		}
		key := imports[receiver.Obj().Pkg().Path()] + "." + receiver.Obj().Name()
		if receivers[key] == "" || seen[key] {
			break
		}
		seen[key] = true
		params = append(params, key)
	}
	for key := range receivers {
		if !seen[key] || (!providers && len(args) != offset+len(receivers)) {
			return nil, fmt.Errorf("bootstrap.Register 需要向 registerGenerated 显式传入唯一已装配的 *%s 实例", key)
		}
	}
	return params, nil
}

// jobPayload 核对参数所指向的类型声明。仅有标识符无法区分业务类型、预定义类型和接口别名。
// 同模块契约直接读源码，外部契约按插件所在模块定位，不执行处理器或依赖插件已生成绑定。
func jobPayload(root, module string, set *token.FileSet, files []*ast.File, file *ast.File, input ast.Expr) (string, error) {
	if ptr, ok := input.(*ast.StarExpr); ok {
		input = ptr.X
	}
	path := module + "/app/job"
	var name string
	switch expr := input.(type) {
	case *ast.Ident:
		name = expr.Name
	case *ast.SelectorExpr:
		path, name = selectorPackage(file, expr), expr.Sel.Name
		if path == "" || !expr.Sel.IsExported() {
			return "", fmt.Errorf("无法确定导入的业务类型 %s", name)
		}
		dir := filepath.Join(root, strings.TrimPrefix(path, module+"/"))
		if strings.HasPrefix(path, module+"/") && !filepath.IsLocal(strings.TrimPrefix(path, module+"/")) {
			return "", fmt.Errorf("无效的契约包 %s", path)
		}
		if !strings.HasPrefix(path, module+"/") {
			pkg, err := build.Default.Import(path, root, build.FindOnly)
			if err != nil {
				return "", err
			}
			dir = pkg.Dir
		}
		var err error
		files, err = goFiles(dir, set)
		if err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("需要具名业务类型或其指针")
	}
	source := &sourceImporter{set: set, root: root, module: module, packages: map[string]*types.Package{path: nil}}
	config := types.Config{IgnoreFuncBodies: true, Importer: source, Error: func(error) {}}
	pkg, _ := config.Check(path, set, files, nil)
	obj, ok := pkg.Scope().Lookup(name).(*types.TypeName)
	if !ok {
		return "", fmt.Errorf("%s 未声明具名业务类型 %s", path, name)
	}
	named, ok := types.Unalias(obj.Type()).(*types.Named)
	if !ok || named.Underlying() == types.Typ[types.Invalid] || types.IsInterface(named) {
		return "", fmt.Errorf("%s 必须是具体的具名业务类型", name)
	}
	switch named.Underlying().(type) {
	case *types.Chan, *types.Signature:
		return "", fmt.Errorf("%s 不能作为 JSON 载荷", name)
	}
	return path + "." + name, nil
}
