package buildpipeline

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-tool/internal/plugin/manifest"
)

func TestFrontendOnlyBuildVerifiesCurrentSourceAndBundle(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "plugin.json", `{"code":"editor","name":"Editor","version":"0.1.0","protocol":{"range":">=0.1.0 <0.2.0"}}`)
	writeFile(t, root, "frontend/package.json", `{"version":"0.1.0","packageManager":"pnpm@10.0.0"}`)
	writeFile(t, root, "frontend/src/frontend.ts", "export default {}")
	writeFile(t, root, "frontend/manifest.json", `{"frontend":{"host_api":"v1","runtime_profile":"admin-v1"},"entries":[{"name":"editor","title":"Editor","type":"component","sandbox":"trusted"}],"capabilities":[{"kind":"field-editor","entry":"editor","title":"Editor","code":"demo.editor"}]}`)
	run := func(_ context.Context, dir, name string, _ ...string) ([]byte, error) {
		if name != "pnpm" {
			t.Fatalf("纯前端不执行 %s", name)
		}
		outputDir := filepath.Join(dir, "dist")
		writeFile(t, outputDir, "frontend.mjs", "export default {}")
		writeFrontendBuildDescriptor(t, outputDir, "frontend.mjs", nil)
		return nil, nil
	}
	result, err := buildWithRunners(t.Context(), Options{Dir: root}, run, func(context.Context, string) ([]byte, error) { t.Fatal("纯前端不执行导出器"); return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := RecordBuild(t.Context(), root, result, nil); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(result.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var value plugin.Manifest
	if err := json.Unmarshal(body, &value); err != nil || value.Code != "editor" || value.ID != value.Code || value.Runtime != "" || len(value.Capabilities) != 1 || value.Capabilities[0].Code != "demo.editor" {
		t.Fatalf("前端声明 %v %v", value, err)
	}
	if err := VerifyBuild(t.Context(), root, body, value, "", result.FrontendPath); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"frontend/dist/frontend.mjs", "frontend/src/frontend.ts"} {
		writeFile(t, root, input, "export default {x:1}")
		if err := VerifyBuild(t.Context(), root, body, value, "", result.FrontendPath); err == nil {
			t.Fatalf("应拒绝修改后的 %s", input)
		}
		writeFile(t, root, input, "export default {}")
	}
	if err := VerifyBuild(t.Context(), root, append(body, ' '), value, "", result.FrontendPath); err == nil {
		t.Fatal("应拒绝旧清单")
	}
}

func TestVerifyBuildRejectsReplacedRunner(t *testing.T) {
	root := createPlugin(t, true, false)
	path := filepath.Join(root, "release/bin/demo")
	value := plugin.Manifest{Code: "demo", Runtime: plugin.RuntimeBoth}
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "release/manifest.json", string(body))
	writeFile(t, root, "release/bin/demo", "v1")
	if err := RecordBuild(t.Context(), root, Result{ManifestPath: filepath.Join(root, "release/manifest.json"), BinaryPath: path}, nil); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBuild(t.Context(), root, body, value, path, ""); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "release/bin/demo", "v2")
	if err := VerifyBuild(t.Context(), root, body, value, path, ""); err == nil {
		t.Fatal("同版本的其他 Runner 不应被打包")
	}
}

func TestVerifyBuildTracksLocalGoDependencies(t *testing.T) {
	for _, source := range []string{"replace", "workspace"} {
		t.Run(source, func(t *testing.T) {
			root, dep := createPlugin(t, true, false), t.TempDir()
			mod := "module example.com/demo\n\ngo 1.27.0\n"
			if source == "workspace" {
				work := filepath.Join(root, "go.work")
				writeFile(t, root, "go.work", fmt.Sprintf("go 1.27.0\nuse (\n .\n %q\n)\n", filepath.ToSlash(dep)))
				t.Setenv("GOWORK", work)
			} else {
				t.Setenv("GOWORK", "off")
				mod += fmt.Sprintf("require example.com/lib v0.0.0\nreplace example.com/lib => %q\n", filepath.ToSlash(dep))
			}
			writeFile(t, root, "go.mod", mod)
			writeFile(t, root, "cmd/demo/main.go", "package main\nimport \"example.com/lib\"\nfunc main(){println(lib.Value)}\n")
			writeFile(t, dep, "go.mod", "module example.com/lib\n\ngo 1.27.0\n")
			writeFile(t, dep, "lib.go", "package lib\nimport _ \"embed\"\n//go:embed value.txt\nvar Value string\n")
			writeFile(t, dep, "value.txt", "1")
			path := filepath.Join(root, "release/bin/demo")
			value := plugin.Manifest{Code: "demo", Runtime: plugin.RuntimeBoth}
			body, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, root, "release/manifest.json", string(body))
			writeFile(t, root, "release/bin/demo", "v1")
			record := func() {
				t.Helper()
				if err := RecordBuild(t.Context(), root, Result{ManifestPath: filepath.Join(root, "release/manifest.json"), BinaryPath: path}, nil); err != nil {
					t.Fatal(err)
				}
			}
			record()
			writeFile(t, dep, "unused/other.go", "package other\n")
			if err := VerifyBuild(t.Context(), root, body, value, path, ""); err != nil {
				t.Fatalf("未引入的包不影响 Runner: %v", err)
			}
			for _, change := range []struct{ file, body string }{
				{"value.txt", "2"},
				{"lib.go", "package lib\nconst Value = 3\n"},
			} {
				writeFile(t, dep, change.file, change.body)
				if err := VerifyBuild(t.Context(), root, body, value, path, ""); err == nil {
					t.Fatalf("依赖 %s 变化后仍接受旧 Runner", change.file)
				}
				writeFile(t, root, "release/bin/demo", change.body)
				record()
				if err := VerifyBuild(t.Context(), root, body, value, path, ""); err != nil {
					t.Fatalf("重新构建后未通过: %v", err)
				}
			}
		})
	}
}

func TestVerifyBuildTracksTargetSpecificDependency(t *testing.T) {
	t.Setenv("GOWORK", "off")
	root, dep := createPlugin(t, true, false), t.TempDir()
	target := Platform{OS: "windows", Arch: "amd64"}
	if runtime.GOOS == target.OS {
		target.OS = "linux"
	}
	writeFile(t, root, "go.mod", fmt.Sprintf("module example.com/demo\n\ngo 1.27.0\nrequire example.com/lib v0.0.0\nreplace example.com/lib => %q\n", filepath.ToSlash(dep)))
	writeFile(t, root, "sparq.build.yaml", "version: 1\ngo:\n  tags: production\n")
	writeFile(t, root, "cmd/demo/platform.go", "//go:build production && "+target.OS+"\n\npackage main\nimport _ \"example.com/lib\"\n")
	writeFile(t, dep, "go.mod", "module example.com/lib\n\ngo 1.27.0\n")
	writeFile(t, dep, "lib.go", "package lib\nconst Value = 1\n")
	body := `{"code":"demo","runtime":"remote"}`
	writeFile(t, root, "release/manifest.json", body)
	writeFile(t, root, "release/bin/demo", "target")
	binary := PlatformBinary{Platform: target, Path: filepath.Join(root, "release/bin/demo")}
	if err := RecordBuild(t.Context(), root, Result{ManifestPath: filepath.Join(root, "release/manifest.json")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := RecordBuild(t.Context(), root, Result{}, []PlatformBinary{binary}); err != nil {
		t.Fatal(err)
	}
	value := plugin.Manifest{Code: "demo", Runtime: plugin.RuntimeRemote}
	if err := VerifyBuild(t.Context(), root, []byte(body), value, binary.Path, ""); err != nil {
		t.Fatal(err)
	}
	before, err := SourceFingerprint(t.Context(), root, target)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dep, "lib.go", "package lib\nconst Value = 2\n")
	after, err := SourceFingerprint(t.Context(), root, target)
	if err != nil || before.SHA256 == after.SHA256 {
		t.Fatalf("发布缓存未跟踪目标平台依赖: %v", err)
	}
	if err := VerifyBuild(t.Context(), root, []byte(body), value, binary.Path, ""); err == nil {
		t.Fatal("仅在其他发布平台启用的依赖变化后仍接受旧 Runner")
	}
}

func TestCallReportChecksActualImports(t *testing.T) {
	root := createPlugin(t, true, false)
	writeFile(t, root, "app/orders/provider.go", `package orders
import (
 sdk "net/http"
 remote "github.com/zane-xin/sparq-protocol/sdk"
 marketplace "github.com/zane-xin/sparq-platform/plugin"
 impostor "example.com/sdk"
)
func call() {
 sdk.NewRequest("GET", "/", nil)
 impostor.NewRequest("fake", nil)
 impostor.Call(ctx, caller, "fake", nil)
 remote.NewRequest("shop.order.read", nil)
 remote.Call[Input, Output](ctx, caller, dynamicName, req)
 marketplace.Call[Input, Output](ctx, caller, Target{Plugin:"cms"}, "cms.read", req)
 remote := other{}
 remote.NewRequest("fake", nil)
}`)
	item, err := manifest.Load(filepath.Join(root, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := CallReport(root, item)
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Calls []callSite `json:"calls"`
	}
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Calls) != 3 || report.Calls[0].Capability != "shop.order.read" || !report.Calls[1].Review ||
		report.Calls[2].Capability != "cms.read" || report.Calls[2].Target != "cms" {
		t.Fatalf("报告只能包含实际 SDK 调用，得到 %s", body)
	}
}

func TestCallReportChecksTypedReceivers(t *testing.T) {
	root := createPlugin(t, true, false)
	writeFile(t, root, "app/orders/provider.go", `package orders
import (
 remote "github.com/zane-xin/sparq-protocol/sdk"
 plugin "github.com/zane-xin/sparq-protocol/plugin"
 settings "github.com/zane-xin/sparq-protocol/facades/settings"
)
type Service struct {
 caller remote.Caller
 settings settings.Client
}
func (s *Service) load(runtime plugin.Runtime, target remote.TargetedCaller, other LocalClient) {
 s.caller.Call(ctx, req)
 s.settings.GetValues(ctx, in)
 settings.New(s.caller).GetInstanceValues(ctx,in)
 runtime.Caller().Call(ctx, remote.Request{Capability:"catalog.list"})
 target.CallTarget(ctx, selector, remote.Request{Capability:"shop.detail"})
 other.Call(ctx, req)
 other.GetValues(ctx, in)
}`)
	body, err := CallReport(root, manifest.Manifest{Code: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Calls []callSite `json:"calls"`
	}
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	calls := report.Calls
	if len(calls) != 5 || !calls[0].Review || calls[1].Capability != "settings.values.get" ||
		calls[2].Function != "GetInstanceValues" || calls[2].Review || calls[3].Capability != "catalog.list" ||
		calls[4].Capability != "shop.detail" || !calls[4].Review {
		t.Fatalf("接收器或动态目标识别错误: %s", body)
	}
}

func TestCallReportPreservesDynamicLocations(t *testing.T) {
	root := createPlugin(t, true, false)
	writeFile(t, root, "app/orders/provider.go", `package orders
import "github.com/zane-xin/sparq-protocol/sdk"
import schema "github.com/zane-xin/sparq-protocol/contracts/schema"
import platform "github.com/zane-xin/sparq-platform/plugin"
const order="shop.order."
func call(client platform.Caller){
 sdk.Call(ctx,client,order+"pay",req)
 sdk.NewRequestFromName(schema.CapabilityRuntimeExecute, req)
 sdk.Call(ctx,client,unknown,req)
 client.Invoke(ctx,Target{Plugin:"shop"},Request{Capability:"shop.detail"})
}`)
	writeFile(t, root, "app/orders/other_test.go", `package orders
func test(){sdk.Call(ctx,client,"unused.test",req)}`)
	item, err := manifest.Load(filepath.Join(root, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	calls, err := CallReport(root, item)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"shop.order.pay", "schema.runtime.execute", `"review":true`, `"target":"shop"`, `"line":7`} {
		if !strings.Contains(string(calls), expected) {
			t.Fatalf("调用报告缺少 %s: %s", expected, calls)
		}
	}
	if strings.Contains(string(calls), "unused.test") {
		t.Fatal("报告计入测试文件")
	}
}
