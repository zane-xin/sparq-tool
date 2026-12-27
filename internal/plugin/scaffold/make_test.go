package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-tool/internal/plugin/localplugins"
	"github.com/zane-xin/sparq-tool/internal/plugin/manifest"
)

func readScaffoldFile(t *testing.T, root, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
func writeScaffoldFile(t *testing.T, root, path, body string) {
	t.Helper()
	path = filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestMakeUsesSingleRegistrationAndPreservesHandlers(t *testing.T) {
	root, err := Plugin(PluginOptions{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop")})
	if err != nil {
		t.Fatal(err)
	}
	register := readScaffoldFile(t, root, "bootstrap/register.go")
	for _, opts := range []MakeOptions{
		{Kind: "cap", Name: "Detail"}, {Kind: "job", Name: "Order"}, {Kind: "job", Name: "Another"},
		{Kind: "schedule", Name: "CloseOrders"}, {Kind: "schedule", Name: "RunOrder", Job: "order"},
		{Kind: "hook", Name: "BeforeCreate"}, {Kind: "hook-listener", Name: "CheckOrder"},
		{Kind: "event", Name: "OrderPaid"}, {Kind: "event-listener", Name: "GrantPoints"},
		{Kind: "event-listener", Name: "Monitor", Target: "shop:order.*"},
	} {
		opts.Dir = root
		if err := Make(opts); err != nil {
			t.Fatalf("%s %s: %v", opts.Kind, opts.Name, err)
		}
	}
	if mode, err := localplugins.IndexedRuntime(root); err != nil || mode != plugin.RuntimeBoth {
		t.Fatalf("索引 %v %v", mode, err)
	}
	if readScaffoldFile(t, root, "bootstrap/register.go") != register {
		t.Fatal("重复改写了固定装配入口")
	}
	assertFileContains(t, root, "manifest/caps.go", `Name: "shop.detail"`)
	assertFileContains(t, root, "manifest/event.go", `Name: "order.paid"`)
	assertFileExcludes(t, root, "manifest/manifest.go", "shop.detail", "order.paid")
	assertPathNotExists(t, root, "app/schedule/run_order.go")
	for _, s := range []string{"HandleJob(", "HandleSchedule(", "HandleEvent(", "HandleHook(", "RegisterProvider(", "events.WithEnvelope(", "scheduler.WithRun("} {
		assertFileContains(t, root, "bootstrap/registry_gen.go", s)
	}
	original := readScaffoldFile(t, root, "app/job/order.go") + "\n// 已实现订单业务。\n"
	writeScaffoldFile(t, root, "app/job/order.go", original)
	if err := Make(MakeOptions{Dir: root, Kind: "job", Name: "Order"}); err == nil || readScaffoldFile(t, root, "app/job/order.go") != original {
		t.Fatalf("重名任务破坏手写代码 %v", err)
	}
	generated, err := manifest.GenerateGo(manifest.GoGenerateOptions{ManifestPath: filepath.Join(root, "plugin.json")})
	if err != nil {
		t.Fatal(err)
	}
	if err := manifest.CheckGo(generated); err != nil {
		t.Fatal(err)
	}
	actual := readScaffoldFile(t, root, "bootstrap/registry_gen.go")
	writeScaffoldFile(t, root, "bootstrap/registry_gen.go", "package bootstrap")
	if err := manifest.CheckGo(generated); err == nil {
		t.Fatal("未发现绑定过期")
	}
	if err := manifest.WriteGo(generated); err == nil || readScaffoldFile(t, root, "bootstrap/registry_gen.go") != "package bootstrap" {
		t.Fatal("允许覆盖手写文件")
	}
	writeScaffoldFile(t, root, "bootstrap/registry_gen.go", actual)
}

func TestMakeCreatesEventBeforeMenuValidation(t *testing.T) {
	root, err := Plugin(PluginOptions{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop")})
	if err != nil {
		t.Fatal(err)
	}
	const path = "manifest/manifest.go"
	compose := readScaffoldFile(t, root, path)
	for _, other := range []string{"Settings().ApplyTo(&base)", "Menus().ApplyTo(&copy)"} {
		source := strings.Replace(compose, "plugin.ValidateManifest(base)", other, 1)
		writeScaffoldFile(t, root, path, source)
		if err := Make(MakeOptions{Dir: root, Kind: "event", Name: "OrderPaid"}); err == nil {
			t.Fatalf("不能将 %s 视为当前清单的校验位置", other)
		}
		assertPathNotExists(t, root, "manifest/event.go")
		if readScaffoldFile(t, root, path) != source {
			t.Fatal("未定位到校验位置时改写了组合入口")
		}
	}

	writeScaffoldFile(t, root, "manifest/menus.go", `package manifest
import "github.com/zane-xin/sparq-protocol/plugin/menu"
func Menus() menu.Manifest { return menu.Manifest{} }`)
	compose = strings.Replace(compose, "return base, plugin.ValidateManifest(base)", `if err := Menus().ApplyTo(&base); err != nil {
		return plugin.Manifest{}, err
	}
	return base, nil`, 1)
	writeScaffoldFile(t, root, path, compose)
	if err := Make(MakeOptions{Dir: root, Kind: "event", Name: "OrderPaid"}); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, root, "manifest/event.go", `Name: "order.paid"`)
	result := readScaffoldFile(t, root, path)
	insert := strings.Index(result, "base.Events = append(")
	if insert < 0 || insert >= strings.Index(result, "Menus().ApplyTo(&base)") {
		t.Fatal("新事件必须在菜单校验整份清单之前合入")
	}
}

func TestMakeAppendsHandwrittenEventDeclaration(t *testing.T) {
	root, err := Plugin(PluginOptions{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop")})
	if err != nil {
		t.Fatal(err)
	}
	writeScaffoldFile(t, root, "app/contract/order.go", `package contract
const OrderPaid = "order.paid"`)
	writeScaffoldFile(t, root, "manifest/event.go", `package manifest
import (
    "github.com/zane-xin/sparq-protocol/capability"
    "github.com/zane-xin/sparq-protocol/plugin"
    appcontract "sparq.xin/sparq-plugins-shop/app/contract"
)
var Events = []plugin.Event{{
    Name: appcontract.OrderPaid,
    Payload: capability.SchemaRef{Ref:"sparq.xin/sparq-plugins-shop/contract.OrderPaid", Version:"v1"},
}}`)
	compose := readScaffoldFile(t, root, "manifest/manifest.go")
	compose = strings.Replace(compose, "return base,", "base.Events = append(base.Events, Events...)\n\treturn base,", 1)
	writeScaffoldFile(t, root, "manifest/manifest.go", compose)
	if err := Make(MakeOptions{Dir: root, Kind: "event", Name: "OrderShipped"}); err != nil {
		t.Fatal(err)
	}
	if readScaffoldFile(t, root, "manifest/manifest.go") != compose {
		t.Fatal("追加事件时不应重复修改清单组装入口")
	}
	assertFileContains(t, root, "manifest/event.go", "appcontract.OrderPaid")
	definitions, err := manifest.Declarations(root)
	if err != nil {
		t.Fatal(err)
	}
	events := definitions["Events"]
	if len(events) != 2 || events[0].Name != "order.paid" || events[1].Name != "order.shipped" {
		t.Fatalf("事件声明应保留原有顺序并追加新事件，得到 %+v", events)
	}
}

func TestMakeValidatesMethodAndScheduleTarget(t *testing.T) {
	root, err := Plugin(PluginOptions{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop")})
	if err != nil {
		t.Fatal(err)
	}
	if err := Make(MakeOptions{Dir: root, Kind: "job", Name: "Invoice"}); err != nil {
		t.Fatal(err)
	}
	jobs := readScaffoldFile(t, root, "manifest/jobs.go")
	writeScaffoldFile(t, root, "manifest/jobs.go", strings.Replace(jobs, `Name: "invoice"`, `Name: "invoice",Method:"Issue"`, 1))
	opts := manifest.GoGenerateOptions{ManifestPath: filepath.Join(root, "plugin.json")}
	if _, err := manifest.GenerateGo(opts); err == nil || !strings.Contains(err.Error(), "Issue") {
		t.Fatalf("找不到实现时应定位具体方法 %v", err)
	}
	for _, signature := range []string{"(id int)error", "(ctx context.Context)(int,error)", "(ctx context.Context,a Input,b Input)error"} {
		writeScaffoldFile(t, root, "app/job/invoice.go", `package job
import "context"
type Input struct{}
func Issue`+signature+`{panic("test")}`)
		if _, err := manifest.GenerateGo(opts); err == nil || !strings.Contains(err.Error(), "签名") {
			t.Fatalf("无效签名 %v", err)
		}
	}
	writeScaffoldFile(t, root, "app/job/invoice.go", `package job
import "context"
type Input struct{}
func Issue(ctx context.Context,in Input)error{return nil}`)
	generated, err := manifest.GenerateGo(opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(generated.Content), "app/job.Input") || !strings.Contains(string(generated.Content), "job.Issue") {
		t.Fatal("未从显式方法生成载荷类型")
	}
	unchanged := readScaffoldFile(t, root, "manifest/manifest.go")
	for _, target := range []string{"invoice", "missing", "other:invoice"} {
		if err := Make(MakeOptions{Dir: root, Kind: "schedule", Name: "Daily", Job: target}); err == nil || !strings.Contains(err.Error(), target) {
			t.Fatalf("无效投递目标 %v", err)
		}
		assertPathNotExists(t, root, "manifest/schedules.go")
		if readScaffoldFile(t, root, "manifest/manifest.go") != unchanged {
			t.Fatal("校验失败后未恢复清单")
		}
	}
}

func TestMakeChecksListenerContracts(t *testing.T) {
	root, err := Plugin(PluginOptions{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop")})
	if err != nil {
		t.Fatal(err)
	}
	for _, opts := range []MakeOptions{
		{Kind: "hook", Name: "BeforeCreate"},
		{Kind: "hook-listener", Name: "CheckOrder", Target: "shop:before.create"},
		{Kind: "event", Name: "OrderPaid"},
		{Kind: "event-listener", Name: "GrantPoints", Target: "order.paid"},
		{Kind: "event-listener", Name: "Monitor", Target: "shop:order.*"},
		{Kind: "event-listener", Name: "OnCoupon", Target: "coupon:coupon.used", Contract: "example.com/coupon/contract"},
		{Kind: "hook-listener", Name: "CheckCoupon", Target: "coupon:before.use", Contract: "example.com/coupon/contract"},
	} {
		opts.Dir = root
		if err := Make(opts); err != nil {
			t.Fatalf("%s 生成失败 %v", opts.Name, err)
		}
	}
	for _, expected := range []string{
		`Input.Ref = "sparq.xin/sparq-plugins-shop/contract.BeforeCreateInput"`,
		`Patch.Ref = "sparq.xin/sparq-plugins-shop/contract.BeforeCreatePatch"`,
		`Payload.Ref = "sparq.xin/sparq-plugins-shop/contract.OrderPaid"`,
		`Payload.Ref = "example.com/coupon/contract.CouponUsed"`,
		`Patch.Ref = "example.com/coupon/contract.BeforeUsePatch"`,
		`Input.Version = "v1"`, `Patch.Version = "v1"`, `Payload.Version = "v1"`,
	} {
		assertFileContains(t, root, "bootstrap/registry_gen.go", expected)
	}
	if strings.Contains(readScaffoldFile(t, root, "bootstrap/registry_gen.go"), `case "monitor"`) {
		t.Fatal("不能为通配订阅生成固定 Payload")
	}
	opts := manifest.GoGenerateOptions{ManifestPath: filepath.Join(root, "plugin.json")}
	for _, test := range []struct{ path, before, after, message string }{
		{"app/hook/check_order.go", "contract.BeforeCreateInput", "contract.OrderPaid", "Input 契约"},
		{"contract/before_create.go", "HookResult[BeforeCreatePatch]", "HookResult[OrderPaid]", "Patch 契约"},
		{"app/hook/check_order.go", "contract.BeforeCreateResult", "contract.OrderPaid", "HookResult"},
		{"app/event/grant_points.go", "contract.OrderPaid", "contract.BeforeCreateInput", "Payload 契约"},
		{"app/event/grant_points.go", "contract.OrderPaid", "string", "公开类型"},
		{"app/event/monitor.go", "events.Envelope", "string", "events.Envelope"},
		{"manifest/event_listeners.go", `Event: "order.paid"`, `Event: "order.paid", Version:"v2"`, "契约版本"},
		{"manifest/hook_listeners.go", "shop:before.create", "shop:before.missing", "未声明"},
	} {
		original := readScaffoldFile(t, root, test.path)
		writeScaffoldFile(t, root, test.path, strings.Replace(original, test.before, test.after, 1))
		if _, err := manifest.GenerateGo(opts); err == nil || !strings.Contains(err.Error(), test.message) {
			t.Fatalf("%s 改为 %s 后应提示 %s，实际错误 %v", test.path, test.after, test.message, err)
		}
		writeScaffoldFile(t, root, test.path, original)
	}
	body := readScaffoldFile(t, root, "manifest/event_listeners.go")
	writeScaffoldFile(t, root, "manifest/event_listeners.go", strings.Replace(body, `Event: "coupon:coupon.used"`, `Event: "coupon:coupon.used", Version:"v2"`, 1))
	result, err := manifest.GenerateGo(opts)
	if err != nil || !strings.Contains(string(result.Content), `Payload.Version = "v2"`) {
		t.Fatalf("跨插件监听的公开契约应使用指定版本 %v", err)
	}
}

func TestGenerateSiteDirectivesOncePerProvider(t *testing.T) {
	root, err := Plugin(PluginOptions{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop")})
	if err != nil {
		t.Fatal(err)
	}
	writeScaffoldFile(t, root, "manifest/directive.go", `package manifest
import "github.com/zane-xin/sparq-protocol/site"
var Directives=[]site.DirectiveDeclaration{
{Name:"orders",Kind:site.DirectiveKindData,Provider:"shop",Version:"v1"},
{Name:"items",Kind:site.DirectiveKindData,Provider:"shop",Version:"v1",Method:"ReadItems"},
}`)
	src := readScaffoldFile(t, root, "manifest/manifest.go")
	writeScaffoldFile(t, root, "manifest/manifest.go", strings.Replace(src, "return base,", "base.SiteDirectives=Directives\nreturn base,", 1))
	writeScaffoldFile(t, root, "app/site/shop.go", `package site
import "context"
type Shop struct{}
type Query struct{}
func (Shop) Orders(ctx context.Context,req Query)([]string,error){return []string{},nil}
func (*Shop) ReadItems(ctx context.Context)([]string,error){return nil,nil}`)
	generated, err := manifest.GenerateGo(manifest.GoGenerateOptions{ManifestPath: filepath.Join(root, "plugin.json")})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(generated.Content), "site.template.data.resolve") != 1 || !strings.Contains(string(generated.Content), "ReadItems") {
		t.Fatal("应为同一 Provider 汇总指令取数入口")
	}
}

func TestScaffoldOnlyDeclaresSelectedLifecycleOperations(t *testing.T) {
	root, err := Plugin(PluginOptions{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop"), Operations: []string{"migrate", "install", "deactivate"}})
	if err != nil {
		t.Fatal(err)
	}
	assertPathNotExists(t, root, "bootstrap/rollback.go")
	assertPathNotExists(t, root, "bootstrap/uninstall.go")
	assertPathNotExists(t, root, "bootstrap/activate.go")
	value := plugin.Manifest{Code: "shop", Lifecycle: plugin.LifecycleManifest{Operations: []plugin.LifecyclePhase{plugin.PhaseMigrate, plugin.PhaseInstall, plugin.PhaseDeactivate}}}
	if err := manifest.ValidateOperations(root, value); err != nil {
		t.Fatal(err)
	}
	writeScaffoldFile(t, root, "bootstrap/install.go", "package bootstrap\nfunc (Instance) Install() error{return nil}")
	if err := manifest.ValidateOperations(root, value); err == nil || !strings.Contains(err.Error(), "install") {
		t.Fatalf("无效生命周期签名 %v", err)
	}
}

func TestMakeConnectsExistingJobList(t *testing.T) {
	root, err := Plugin(PluginOptions{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop")})
	if err != nil {
		t.Fatal(err)
	}
	writeScaffoldFile(t, root, "manifest/jobs.go", `package manifest
import "github.com/zane-xin/sparq-protocol/plugin"
var Jobs=[]plugin.Job{}`)
	if err = Make(MakeOptions{Dir: root, Kind: "job", Name: "Charge"}); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, root, "bootstrap/registry_gen.go", `HandleJob("charge"`)
	assertFileContains(t, root, "manifest/manifest.go", "base.Jobs = append(base.Jobs, Jobs...)")
	if _, err := localplugins.IndexedRuntime(root); err != nil {
		t.Fatal(err)
	}
}

func TestMakeRechecksExpiredIndex(t *testing.T) {
	root, err := Plugin(PluginOptions{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop")})
	if err != nil {
		t.Fatal(err)
	}
	path := "manifest/manifest.go"
	src := strings.Replace(readScaffoldFile(t, root, path), "plugin.RuntimeBoth", "plugin.RuntimeRemote", 1)
	writeScaffoldFile(t, root, path, src)
	if err := Make(MakeOptions{Dir: root, Kind: "job", Name: "Charge"}); err != nil {
		t.Fatal(err)
	}
	if mode, err := localplugins.IndexedRuntime(root); err != nil || mode != plugin.RuntimeRemote {
		t.Fatalf("发现索引没有记录重新组合后的运行方式: %q %v", mode, err)
	}
}

func TestMakeKeepsJobDeclarationOnFailure(t *testing.T) {
	for _, tc := range []struct{ name, change string }{
		{"重复接入", "base.Jobs=Jobs; base.Jobs=Jobs"},
		{"引用未接入", "_ = Jobs"},
		{"提前返回", `if base.Code == "shop" {return base,nil}`},
		{"重复覆盖运行方式", "(base).Runtime=plugin.RuntimeRemote"},
		{"循环覆盖运行方式", "for _,base.Runtime=range []plugin.RuntimeKind{plugin.RuntimeRemote}{}"},
		{"覆盖已有计划", "base.Jobs=[]plugin.Job{}"},
		{"无法确认运行方式", "if flag {base.Runtime=plugin.RuntimeLocal}"},
		{"索引写入失败", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := Plugin(PluginOptions{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop")})
			if err != nil {
				t.Fatal(err)
			}
			const jobs = "manifest/jobs.go"
			const compose = "manifest/manifest.go"
			const registry = "bootstrap/registry_gen.go"
			writeScaffoldFile(t, root, jobs, `package manifest
import "github.com/zane-xin/sparq-protocol/plugin"
var Jobs = []plugin.Job{}`)
			if tc.change != "" {
				writeScaffoldFile(t, root, compose, strings.Replace(readScaffoldFile(t, root, compose), "return base,", tc.change+"\nreturn base,", 1))
			} else {
				path := filepath.Join(root, ".cache", "sparq", "local.json")
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0755); err != nil {
					t.Fatal(err)
				}
			}
			before := map[string]string{}
			for _, file := range []string{jobs, compose, registry} {
				before[file] = readScaffoldFile(t, root, file)
			}
			err = Make(MakeOptions{Dir: root, Kind: "job", Name: "Charge"})
			if err == nil {
				t.Fatal("无法保证绑定与索引一致时不应成功")
			}
			if tc.change == "" && !strings.Contains(err.Error(), "索引") {
				t.Fatal(err)
			}
			if tc.name == "无法确认运行方式" && !strings.Contains(err.Error(), "manifest generate") {
				t.Fatal(err)
			}
			for file, original := range before {
				if readScaffoldFile(t, root, file) != original {
					t.Fatalf("失败后没有恢复 %s", file)
				}
			}
			assertPathNotExists(t, root, "app/job/charge.go")
		})
	}
}

func TestMakeRecognizesHostAndLocalResourceEvents(t *testing.T) {
	for _, local := range []bool{true, false} {
		root, err := Plugin(PluginOptions{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop")})
		if err != nil {
			t.Fatal(err)
		}
		if local {
			if err := Make(MakeOptions{Dir: root, Kind: "event", Name: "ResourceCreated"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := Make(MakeOptions{Dir: root, Kind: "event-listener", Target: "resource.created", Name: "Index"}); err != nil {
			t.Fatal(err)
		}
		if local {
			assertFileContains(t, root, "bootstrap/registry_gen.go", "sparq.xin/sparq-plugins-shop/contract.ResourceCreated")
			assertFileContains(t, root, "app/event/index.go", "contract.ResourceCreated")
		} else {
			assertFileContains(t, root, "bootstrap/registry_gen.go", "github.com/zane-xin/sparq/schema/contract.RecordCreatedPayload")
			assertFileContains(t, root, "manifest/event_listeners.go", `Version: "1.0.0"`)
			assertFileContains(t, root, "app/event/index.go", "contract.RecordCreatedPayload")
		}
	}
}
