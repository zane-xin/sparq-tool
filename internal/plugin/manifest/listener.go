package manifest

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/token"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/zane-xin/sparq-protocol/capability"
	"github.com/zane-xin/sparq/schema/contract"
)

func (d *declaration) contractField(name string) *capability.SchemaRef {
	switch name {
	case "Input":
		return &d.Input
	case "Output":
		return &d.Output
	case "Patch":
		return &d.Patch
	case "Payload":
		return &d.Payload
	}
	return nil
}

// 定义方声明和监听方签名由不同的插件维护。生成时可核对本插件声明，跨插件留到实例绑定。
func declaredContract(file *ast.File, expr ast.Expr, constants map[string]string) (capability.SchemaRef, error) {
	var ref capability.SchemaRef
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		return ref, fmt.Errorf("需要静态的 capability.SchemaRef 声明")
	}
	for _, field := range lit.Elts {
		kv, ok := field.(*ast.KeyValueExpr)
		if !ok {
			return ref, fmt.Errorf("契约必须通过 Ref 和 Version 声明")
		}
		name, ok := kv.Key.(*ast.Ident)
		value := staticString(file, kv.Value, constants)
		if !ok || value == "" {
			return ref, fmt.Errorf("无法确定契约引用或版本")
		}
		switch name.Name {
		case "Ref":
			ref.Ref = value
		case "Version":
			ref.Version = value
		}
	}
	return ref, nil
}

func contractVersion(version string) string {
	if version == "" {
		return "v1"
	}
	return version
}

func (b *binding) listenerContract(root, module string, file *ast.File, fn *ast.FuncDecl) error {
	input := fn.Type.Params.List[1].Type
	if b.field == "EventListeners" && strings.ContainsAny(b.Event, "*#") {
		typ, ok := input.(*ast.SelectorExpr)
		if !ok || typ.Sel.Name != "Envelope" || selectorPackage(file, typ) != "github.com/zane-xin/sparq/events" || b.Payload != (capability.SchemaRef{}) {
			return fmt.Errorf("通配事件必须接收 events.Envelope，不能指定单一 Payload")
		}
		return nil
	}
	typ, ok := input.(*ast.SelectorExpr)
	if !ok || !typ.Sel.IsExported() || !publicContract(selectorPackage(file, typ)) {
		return fmt.Errorf("精确监听必须接收 contract 包的公开类型")
	}
	version := contractVersion(b.Version)
	set := func(field string, ref string) error {
		target := b.contractField(field)
		if target.Ref != "" && target.Ref != ref || target.Version != "" && target.Version != version {
			return fmt.Errorf("%s 与方法签名 %s@%s 不一致", field, ref, version)
		}
		*target = capability.SchemaRef{Ref: ref, Version: version}
		return nil
	}
	if b.field == "EventListeners" {
		return set("Payload", b.inputRef)
	}
	if err := set("Input", b.inputRef); err != nil {
		return err
	}
	ref, err := hookPatchRef(root, module, file, fn.Type.Results.List[0].Type)
	if err != nil {
		return err
	}
	return set("Patch", ref)
}

func publicContract(pkg string) bool {
	return (strings.HasSuffix(pkg, "/contract") || strings.Contains(pkg, "/contract/")) && !strings.Contains("/"+pkg+"/", "/internal/")
}

// HookResult 的别名可能与补丁名称不同。读取别名右侧的实际泛型参数，不能按 Result 后缀猜测。
func hookPatchRef(root, module string, file *ast.File, result ast.Expr) (string, error) {
	var owner string
	if alias, ok := result.(*ast.SelectorExpr); ok {
		owner = selectorPackage(file, alias)
		if !publicContract(owner) || !alias.Sel.IsExported() {
			return "", fmt.Errorf("Hook 结果必须引用公开的 hooks.HookResult 别名")
		}
		dir := filepath.Join(root, strings.TrimPrefix(owner, module+"/"))
		if !strings.HasPrefix(owner, module+"/") {
			// 仅定位外部别名的源码。直接写 HookResult[T] 时无需查找依赖目录。
			pkg, err := build.Default.Import(owner, root, build.FindOnly)
			if err != nil {
				return "", fmt.Errorf("定位 Hook 结果契约 %s: %w", owner, err)
			}
			dir = pkg.Dir
		}
		files, err := goFiles(dir, token.NewFileSet())
		if err != nil {
			return "", err
		}
		for _, source := range files {
			for _, decl := range source.Decls {
				gen, ok := decl.(*ast.GenDecl)
				if !ok || gen.Tok != token.TYPE {
					continue
				}
				for _, spec := range gen.Specs {
					typ := spec.(*ast.TypeSpec)
					if typ.Name.Name == alias.Sel.Name && typ.Assign.IsValid() {
						result, file = typ.Type, source
					}
				}
			}
		}
	}
	if generic, ok := result.(*ast.IndexExpr); ok {
		typ, ok := generic.X.(*ast.SelectorExpr)
		if ok && typ.Sel.Name == "HookResult" && selectorPackage(file, typ) == "github.com/zane-xin/sparq/hooks" {
			switch patch := generic.Index.(type) {
			case *ast.Ident:
				if owner != "" && patch.IsExported() {
					return owner + "." + patch.Name, nil
				}
			case *ast.SelectorExpr:
				if pkg := selectorPackage(file, patch); publicContract(pkg) && patch.Sel.IsExported() {
					return pkg + "." + patch.Sel.Name, nil
				}
			}
		}
	}
	return "", fmt.Errorf("Hook 结果必须为 hooks.HookResult[公开补丁类型] 或其公开别名")
}

// ResourceEventPayload 从宿主的公开资源契约取得精确类型和版本，供脚手架和绑定检查共用。
func ResourceEventPayload(event string) (capability.SchemaRef, bool) {
	var payload reflect.Type
	switch event {
	case contract.ResourceCreatedEvent:
		payload = reflect.TypeFor[contract.RecordCreatedPayload]()
	case contract.ResourceUpdatedEvent:
		payload = reflect.TypeFor[contract.RecordUpdatedPayload]()
	case contract.ResourceDeletedEvent:
		payload = reflect.TypeFor[contract.RecordDeletedPayload]()
	case contract.ResourceRestoredEvent:
		payload = reflect.TypeFor[contract.RecordRestoredPayload]()
	case contract.ResourcePurgedEvent:
		payload = reflect.TypeFor[contract.RecordPurgedPayload]()
	default:
		return capability.SchemaRef{}, false
	}
	return capability.SchemaRef{Ref: payload.PkgPath() + "." + payload.Name(), Version: contract.ResourceEventContractVersion}, true
}

func (b binding) compareDefinition(code string, declarations map[string][]declaration) error {
	field, target := "Hooks", b.Hook
	if b.field == "EventListeners" {
		if strings.ContainsAny(b.Event, "*#") {
			return nil
		}
		field, target = "Events", b.Event
	}
	owner, local, qualified := strings.Cut(target, ":")
	if qualified {
		if owner != code {
			return nil
		}
		target = local
	}
	for _, d := range declarations[field] {
		if d.Name != target {
			continue
		}
		if contractVersion(b.Version) != contractVersion(d.Version) {
			return fmt.Errorf("监听器 %s 与 %s %s 的契约版本不一致", b.Name, field, target)
		}
		for _, part := range []string{"Input", "Patch", "Payload"} {
			got, want := *b.contractField(part), *d.contractField(part)
			if got.Ref == "" {
				continue
			}
			if want.Version == "" {
				want.Version = contractVersion(d.Version)
			}
			if got != want {
				return fmt.Errorf("监听器 %s 与 %s %s 的 %s 契约不一致，得到 %s@%s，需要 %s@%s", b.Name, field, target, part, got.Ref, got.Version, want.Ref, want.Version)
			}
		}
		return nil
	}
	// 与宿主匹配顺序一致。无前缀的精确事件先匹配插件自身，其余由宿主核对存在性和可见性。
	if field == "Events" && !qualified {
		if want, known := ResourceEventPayload(target); known && b.Payload != want {
			return fmt.Errorf("监听器 %s 与宿主事件 %s 的载荷契约不一致，得到 %s@%s，需要 %s@%s", b.Name, target, b.Payload.Ref, b.Payload.Version, want.Ref, want.Version)
		}
		return nil
	}
	return fmt.Errorf("监听器 %s 指向本插件未声明的 %s %s", b.Name, field, target)
}
