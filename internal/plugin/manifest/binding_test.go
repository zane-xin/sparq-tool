package manifest

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/zane-xin/sparq-protocol/plugin"
)

func bindingFixture(t *testing.T, body, dir, handler, register string) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/demo\n")
	writeFile(t, filepath.Join(root, "bootstrap/register.go"), "package bootstrap\n"+register)
	writeFile(t, filepath.Join(root, "manifest/manifest.go"), `package manifest
import "github.com/zane-xin/sparq-protocol/plugin"
func Compose(base plugin.Manifest)(plugin.Manifest,error){base.Runtime=plugin.RuntimeBoth;`+body+`;return base,plugin.ValidateManifest(base)}`)
	writeFile(t, filepath.Join(root, "app", dir, "work.go"), "package "+dir+"\n"+handler)
	return root
}

func TestHandlerUsesRegisteredWorker(t *testing.T) {
	const handler = `import "context"
type Worker struct{ Issue func() error }
func New(issue func()error) *Worker{return &Worker{Issue:issue}}
func(w *Worker) Invoice(ctx context.Context)error{return w.Issue()}
func(w *Worker) Check(ctx context.Context)error{return w.Issue()}`
	const register = `import "example.com/demo/app/job"
func Register(){worker:=job.New(func()error{return nil}); registerGenerated(runtime,declaration`
	for _, args := range []string{"", ",nil", ",(*job.Worker)(nil)", ",declaration", ",worker,worker", ",worker"} {
		t.Run("参数"+args, func(t *testing.T) {
			root := bindingFixture(t, `base.Jobs=[]plugin.Job{{Name:"invoice"},{Name:"check"}}`, "job", handler, register+args+")}")
			out, err := generateRegistry(root, "example.com/demo", "demo")
			if args != ",worker" {
				if err == nil || !strings.Contains(err.Error(), "Worker") {
					t.Fatalf("不能静默创建空实例 %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			src := string(out.Content)
			if strings.Count(src, "jobWorker *job.Worker") != 1 || !strings.Contains(src, "jobWorker == nil") || strings.Contains(src, "job.Worker{}") || !strings.Contains(src, ".Invoice(ctx)") || !strings.Contains(src, ".Check(ctx)") {
				t.Fatal(src)
			}
		})
	}
}

func TestJobRequiresConcretePayload(t *testing.T) {
	for _, input := range []string{"any", "string", "error", "interface{}", "Alias", "Unknown", "Contract", "*any", "[]string", "Missing"} {
		t.Run(input, func(t *testing.T) {
			root := bindingFixture(t, `base.Jobs=[]plugin.Job{{Name:"invoice"}}`, "job", `import "context"
type Alias = any
type Unknown any
type Contract interface{Pay()}
func Invoice(ctx context.Context,in `+input+`)error{return nil}`, `func Register(){registerGenerated(runtime,declaration)}`)
			_, err := generateRegistry(root, "example.com/demo", "demo")
			if err == nil || !strings.Contains(err.Error(), "Invoice") || !strings.Contains(err.Error(), "参数") {
				t.Fatalf("未定位到 Invoice 的参数 %s: %v", input, err)
			}
		})
	}
}

func TestPublicResourceEventBinding(t *testing.T) {
	for _, tc := range []struct {
		target, version, payload string
		valid                    bool
	}{
		{"resource.created", "1.0.0", "RecordCreatedPayload", true},
		{"resource.updated", "1.0.0", "RecordUpdatedPayload", true},
		{"resource.created", "v1", "RecordCreatedPayload", false},
		{"resource.created", "1.0.0", "RecordDeletedPayload", false},
		{"demo:resource.created", "1.0.0", "RecordCreatedPayload", false},
		{"other:resource.created", "v1", "RecordDeletedPayload", true},
	} {
		t.Run(tc.target+"/"+tc.version+"/"+tc.payload, func(t *testing.T) {
			root := bindingFixture(t, `base.EventListeners=[]plugin.EventListener{{Name:"index",Event:"`+tc.target+`",Version:"`+tc.version+`"}}`, "event", `import ("context"; "github.com/zane-xin/sparq/schema/contract")
func Index(ctx context.Context,in contract.`+tc.payload+`)error{return nil}`, `func Register(){registerGenerated(runtime,declaration)}`)
			result, err := generateRegistry(root, "example.com/demo", "demo")
			if (err == nil) != tc.valid {
				t.Fatalf("监听结果不符 %v", err)
			}
			if tc.valid && !strings.Contains(string(result.Content), "schema/contract."+tc.payload) {
				t.Fatal("未绑定实际事件载荷")
			}
		})
	}
}

func TestOperationsUseReturnedMethodSet(t *testing.T) {
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{"return plugin.BaseInstance{},nil", false},
		{"if ok {return nil,nil};return &Worker{},nil", false},
		{"return Worker{},nil", false},
		{"return &Worker{},nil", true},
		{"instance:=&Worker{}; return instance,nil", true},
		{"return newWorker(),nil", true},
		{"return &Embedded{},nil", true},
		{"if ok {return &Worker{},nil}; return Other{},nil", false},
		{"if !ok {return nil,err};return &Worker{},nil", true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, "bootstrap/register.go"), `package bootstrap
import ("context";"github.com/zane-xin/sparq-protocol/plugin")
type Helper struct{}
func (Helper) Install(context.Context)error{return nil}
type Other struct{plugin.BaseInstance}
type Worker struct{plugin.BaseInstance}
func (*Worker) Install(context.Context)error{return nil}
type Embedded struct{ Worker }
func newWorker() *Worker{return &Worker{}}
func Register(ok bool,err error) (plugin.Instance,error){`+tc.body+`}`)
			m := plugin.Manifest{Code: "demo", Lifecycle: plugin.LifecycleManifest{Operations: []plugin.LifecyclePhase{plugin.PhaseInstall}}}
			err := ValidateOperations(root, m)
			if (err == nil) != tc.valid || err != nil && !strings.Contains(err.Error(), "install") {
				t.Fatalf("实际返回类型校验错误 %v", err)
			}
		})
	}
}

func TestJobChecksImportedPayload(t *testing.T) {
	for _, tc := range []struct {
		input string
		valid bool
	}{
		{"*data.Invoice", true}, {"InvoiceInput", true}, {"UnknownAlias", false}, {"data.Missing", false}, {"data.Unknown", false}, {"data.Any", false}, {"context.Context", false},
	} {
		t.Run(tc.input, func(t *testing.T) {
			root := bindingFixture(t, `base.Jobs=[]plugin.Job{{Name:"invoice"}}`, "job", `import ("context";data "example.com/demo/contract")
type InvoiceInput = data.Invoice
type UnknownAlias = data.Unknown
func Invoice(ctx context.Context,in `+tc.input+`)error{return nil}`, `func Register(){registerGenerated(runtime,declaration)}`)
			writeFile(t, filepath.Join(root, "contract/input.go"), `package contract
type Invoice struct{ ID int }
type Unknown interface{ID()int}
type Any = any`)
			out, err := generateRegistry(root, "example.com/demo", "demo")
			if (err == nil) != tc.valid {
				t.Fatalf("参数校验结果错误 %v", err)
			}
			if tc.input == "InvoiceInput" && !strings.Contains(string(out.Content), "example.com/demo/app/job.InvoiceInput") {
				t.Fatal("未保留本地业务别名")
			}
			if tc.input == "*data.Invoice" && !strings.Contains(string(out.Content), "example.com/demo/contract.Invoice") {
				t.Fatal("载荷未保留完整导入路径")
			}
		})
	}
}

func TestHostEventContractConstants(t *testing.T) {
	root := bindingFixture(t, "", "event", `import ("context"; "github.com/zane-xin/sparq/schema/contract")
func Index(ctx context.Context,in contract.RecordRestoredPayload)error{return nil}`, `func Register(){registerGenerated(runtime,declaration)}`)
	writeFile(t, filepath.Join(root, "manifest/manifest.go"), `package manifest
import ("github.com/zane-xin/sparq-protocol/plugin";schema "github.com/zane-xin/sparq/schema/contract")
func Compose(base plugin.Manifest)(plugin.Manifest,error){
base.EventListeners=[]plugin.EventListener{{Name:"index",Event:schema.ResourceRestoredEvent,Version:schema.ResourceEventContractVersion}}
return base,plugin.ValidateManifest(base)}`)
	out, err := generateRegistry(root, "example.com/demo", "demo")
	if err != nil || !strings.Contains(string(out.Content), "schema/contract.RecordRestoredPayload") {
		t.Fatalf("宿主常量解析错误 %v", err)
	}
}

func TestOperationsIgnoreExcludedMethods(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "bootstrap/register.go"), `package bootstrap
import "github.com/zane-xin/sparq-protocol/plugin"
type Worker struct{plugin.BaseInstance}
func Register()(plugin.Instance,error){return &Worker{},nil}`)
	writeFile(t, filepath.Join(root, "bootstrap/install_optional.go"), `//go:build optional

package bootstrap
import "context"
func (*Worker) Install(context.Context)error{return nil}`)
	value := plugin.Manifest{Code: "shop", Lifecycle: plugin.LifecycleManifest{Operations: []plugin.LifecyclePhase{plugin.PhaseInstall}}}
	if err := ValidateOperations(root, value); err == nil || !strings.Contains(err.Error(), "install") {
		t.Fatalf("不能使用构建排除的阶段方法 %v", err)
	}
}
