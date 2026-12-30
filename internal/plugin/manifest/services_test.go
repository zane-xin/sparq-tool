package manifest

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestStorageServiceProviderResolvedBeforeBinding(t *testing.T) {
	for _, tc := range []struct {
		name, driver, provider, explicit, input string
		valid                                   bool
	}{
		{"默认编码", "", "vendor", "", "storage.CheckInput", true},
		{"仅修改标题", `Title:"归档"`, "vendor", "", "storage.CheckInput", true},
		{"局部编码", `Code:"nas"`, "vendor.nas", `Provider:"vendor.nas",`, "storage.CheckInput", true},
		{"参数不符", "", "vendor", "", "storage.ReadInput", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := bindingFixture(t, "", "provider", `
import("context";"github.com/zane-xin/sparq-protocol/protocol";"github.com/zane-xin/sparq-protocol/contracts/storage")
type Receiver struct{}
func(p *Receiver) ID()protocol.ProviderID{return "`+tc.provider+`"}
func(p *Receiver) Check(ctx context.Context,input `+tc.input+`)(storage.CheckOutput,error){return storage.CheckOutput{},nil}
`, `func Register(){registerGenerated(runtime,receiver)}`)
			writeFile(t, filepath.Join(root, "manifest", "manifest.go"), `package manifest
import("github.com/zane-xin/sparq-protocol/plugin";"github.com/zane-xin/sparq-protocol/contracts/storage")
var Caps = []plugin.Cap{{`+tc.explicit+`Name:storage.CapabilityObjectCheck}}
func Compose(base plugin.Manifest)(plugin.Manifest,error){
base.Caps=append(base.Caps,Caps...)
err:=plugin.DeclareServices(&base,storage.Driver{`+tc.driver+`})
return base,err}`)
			out, err := generateRegistry(root, "example.com/demo", "vendor")
			if !tc.valid {
				if err == nil || !strings.Contains(err.Error(), "storage.CheckInput") {
					t.Fatalf("未检出错误的存储操作签名 %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Providers) != 1 {
				t.Fatalf("未按 ID 绑定实例 %v", out.Providers)
			}
			code := string(out.Providers[0].Content)
			for _, part := range []string{tc.provider, "storage.object.check", "storage.CheckOutput", "storage.CheckInput", "p.Check"} {
				if !strings.Contains(code, part) {
					t.Fatalf("绑定缺少 %s\n%s", part, code)
				}
			}
		})
	}
}

func TestProviderChecksExtensionInputAndOutput(t *testing.T) {
	for _, output := range []string{"CreateOutput", "QueryOutput"} {
		t.Run(output, func(t *testing.T) {
			root := bindingFixture(t, "", "provider", `
import ("context";"example.org/shop/contract")
type Vendor struct{}
func (v Vendor) Create(ctx context.Context, input contract.CreateInput)(contract.`+output+`,error){panic("unreachable")}`, `func Register(){registerGenerated(runtime,declaration)}`)
			writeFile(t, filepath.Join(root, "manifest", "manifest.go"), `package manifest
import (
	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-protocol/capability"
	"github.com/zane-xin/sparq-protocol/contracts/services"
)
func Compose(base plugin.Manifest) (plugin.Manifest, error) {
	base.Runtime = plugin.RuntimeBoth
	base.Contributions.Version = 1
	base.Caps=[]plugin.Cap{{Name:"logistics.create",Provider:"vendor",
		Input:capability.SchemaRef{Ref:"example.org/shop/contract.CreateInput",Version:"v1"},
		Output:capability.SchemaRef{Ref:"example.org/shop/contract.CreateOutput",Version:"v1"}}}
	err:=plugin.DeclareServices(&base,services.Extension{Contract:services.Ref{Owner:"shop", Name:"logistics", Version:"v1"},SettingsMode:services.ModeNone})
	return base,err
}`)
			_, err := generateRegistry(root, "example.com/demo", "vendor")
			if output == "CreateOutput" && err != nil || output != "CreateOutput" && (err == nil || !strings.Contains(err.Error(), "CreateOutput")) {
				t.Fatalf("扩展契约验证错误 %v", err)
			}
		})
	}
}

func TestOrdinaryCapMayBuildItsSchemaDynamically(t *testing.T) {
	root := bindingFixture(t, `base.Caps=[]plugin.Cap{{Name:"catalog.create",Provider:"ordinary",Input:inputSchema()}}`, "provider", `
import "context"
type Ordinary struct{}
func (v Ordinary) Create(ctx context.Context, input string) error {return nil}`, `func Register(){registerGenerated(runtime,declaration)}`)
	if _, err := generateRegistry(root, "example.com/demo", "vendor"); err != nil {
		t.Fatalf("普通 Cap 不应要求服务类型声明 %v", err)
	}
}
