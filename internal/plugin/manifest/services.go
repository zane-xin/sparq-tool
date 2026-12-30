package manifest

import (
	"fmt"
	"go/ast"
	"strings"

	"github.com/zane-xin/sparq-protocol/contracts/notify"
	"github.com/zane-xin/sparq-protocol/contracts/services"
	"github.com/zane-xin/sparq-protocol/contracts/storage"
	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-protocol/protocol"
)

const (
	storagePackage  = "github.com/zane-xin/sparq-protocol/contracts/storage"
	servicesPackage = "github.com/zane-xin/sparq-protocol/contracts/services"
)

// 服务的代码生成只需要声明类型和局部编码。标题、模板和通知渠道由 Compose 统一校验。
func serviceDeclaration(pkg, name string) bool {
	return pkg == storagePackage && name == "Driver" || pkg == servicesPackage && (name == "Notification" || name == "Extension")
}

func resolveServiceCaps(code string, decls map[string][]declaration) error {
	if len(decls["Services"]) == 0 {
		return nil
	}
	var providers []services.Contribution
	extensions := map[protocol.ProviderID]bool{}
	for _, d := range decls["Services"] {
		var declaration services.Declaration
		switch d.Name {
		case "Driver":
			declaration = storage.Driver{Code: d.Provider}
		case "Notification":
			declaration = services.Notification{Code: d.Provider}
		case "Extension":
			s := services.Resolve(code, "", services.Extension{Code: d.Provider})
			extensions[s.Provider] = true
			continue
		}
		providers = append(providers, services.Resolve(code, "", declaration))
	}
	seen := map[string]bool{}
	for i, d := range decls["Caps"] {
		c := plugin.Cap{Name: d.Name, Provider: protocol.ProviderID(d.Provider), Input: d.Input, Output: d.Output}
		final, fixed, err := plugin.ResolveServiceCap(code, providers, c)
		if err != nil {
			return err
		}
		key := string(final.Provider) + "\x00" + d.Name
		if seen[key] {
			return fmt.Errorf("Provider %s 的能力 %s 重复", final.Provider, d.Name)
		}
		seen[key] = true
		if !fixed && !extensions[final.Provider] {
			continue
		}
		if d.typeErr != nil {
			return d.typeErr
		}
		d.originalProvider = d.Provider
		d.fixedService, d.extensionService = fixed, !fixed
		d.Provider = string(final.Provider)
		d.Input, d.Output = final.Input, final.Output
		decls["Caps"][i] = d
	}
	return nil
}

// 生成的实例直接读取作者的 Caps，补入生成阶段已确定的标识与类型。权限和其他字段继续来自清单。
func renderServiceCap(out *strings.Builder, d declaration, item string) {
	if d.fixedService {
		fmt.Fprintf(out, "if %[1]s.Provider==%[2]q && %[1]s.Name==%[3]q { %[1]s.Provider=%[4]q; %[1]s.Input=%#[5]v; %[1]s.Output=%#[6]v }\n", item, d.originalProvider, d.Name, d.Provider, d.Input, d.Output)
	}
}

// 扩展提供方与定义方独立构建。生成期核对本地实现引用的公开类型，跨插件版本匹配交给宿主。
func validateServiceTypes(file *ast.File, fn *ast.FuncDecl, d declaration) error {
	if !d.fixedService && (!d.extensionService || d.Input.Ref == "" && d.Output.Ref == "") {
		return nil
	}
	if d.Input.Ref == "" || d.Output.Ref == "" || d.Input.Version == "" || d.Input.Version != d.Output.Version ||
		len(fn.Type.Params.List) != 2 || len(fn.Type.Results.List) != 2 ||
		typeName(file, fn.Type.Params.List[1].Type) != d.Input.Ref || typeName(file, fn.Type.Results.List[0].Type) != d.Output.Ref {
		return fmt.Errorf("Provider %s 的 %s 方法 %s 必须匹配契约 %s 和 %s，版本 %s", d.Provider, d.Name, fn.Name.Name, d.Input.Ref, d.Output.Ref, d.Input.Version)
	}
	if d.extensionService {
		for _, expr := range []ast.Expr{fn.Type.Params.List[1].Type, fn.Type.Results.List[0].Type} {
			typ, ok := expr.(*ast.SelectorExpr)
			if !ok || !typ.Sel.IsExported() || !publicContract(selectorPackage(file, typ)) {
				return fmt.Errorf("Provider %s 的 %s 必须使用 contract 包的公开类型", d.Provider, d.Name)
			}
		}
	}
	return nil
}

// 静态解析仅接受协议中公开的具名常量，方法名继续取自声明的 Cap 值。
var serviceNames = map[string]string{
	"github.com/zane-xin/sparq-protocol/contracts/notify.CapabilityDeliveryQuery":            notify.CapabilityDeliveryQuery,
	"github.com/zane-xin/sparq-protocol/contracts/notify.CapabilityDeliveryParseCallback":    notify.CapabilityDeliveryParseCallback,
	"github.com/zane-xin/sparq-protocol/contracts/notify.CapabilityDeliveryValidateTemplate": notify.CapabilityDeliveryValidateTemplate,
	storagePackage + ".CapabilityObjectUpload":                                               storage.CapabilityObjectUpload,
	storagePackage + ".CapabilityObjectDelete":                                               storage.CapabilityObjectDelete,
	storagePackage + ".CapabilityObjectURL":                                                  storage.CapabilityObjectURL,
	storagePackage + ".CapabilityObjectExists":                                               storage.CapabilityObjectExists,
	storagePackage + ".CapabilityObjectStat":                                                 storage.CapabilityObjectStat,
	storagePackage + ".CapabilityObjectRead":                                                 storage.CapabilityObjectRead,
	storagePackage + ".CapabilityObjectPrepareUpload":                                        storage.CapabilityObjectPrepareUpload,
	storagePackage + ".CapabilityObjectMultipartInit":                                        storage.CapabilityObjectMultipartInit,
	storagePackage + ".CapabilityObjectMultipartUpload":                                      storage.CapabilityObjectMultipartUpload,
	storagePackage + ".CapabilityObjectMultipartComplete":                                    storage.CapabilityObjectMultipartComplete,
	storagePackage + ".CapabilityObjectMultipartAbort":                                       storage.CapabilityObjectMultipartAbort,
	storagePackage + ".CapabilityObjectMultipartList":                                        storage.CapabilityObjectMultipartList,
	storagePackage + ".CapabilityObjectCheck":                                                storage.CapabilityObjectCheck,
}
