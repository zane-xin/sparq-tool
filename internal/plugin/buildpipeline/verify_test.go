package buildpipeline

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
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
	if err := RecordBuild(root, result, nil); err != nil {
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
	if err := VerifyBuild(root, body, value, "", result.FrontendPath); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"frontend/dist/frontend.mjs", "frontend/src/frontend.ts"} {
		writeFile(t, root, input, "export default {x:1}")
		if err := VerifyBuild(root, body, value, "", result.FrontendPath); err == nil {
			t.Fatalf("应拒绝修改后的 %s", input)
		}
		writeFile(t, root, input, "export default {}")
	}
	if err := VerifyBuild(root, append(body, ' '), value, "", result.FrontendPath); err == nil {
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
	if err := RecordBuild(root, Result{ManifestPath: filepath.Join(root, "release/manifest.json"), BinaryPath: path}, nil); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBuild(root, body, value, path, ""); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "release/bin/demo", "v2")
	if err := VerifyBuild(root, body, value, path, ""); err == nil {
		t.Fatal("同版本的其他 Runner 不应被打包")
	}
}

func TestCallReportPreservesDynamicLocations(t *testing.T) {
	root := createPlugin(t, true, false)
	writeFile(t, root, "app/orders/provider.go", `package orders
import "github.com/zane-xin/sparq-protocol/sdk"
import schema "github.com/zane-xin/sparq-protocol/contracts/schema"
const order="shop.order."
func call(){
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
	for _, expected := range []string{"shop.order.pay", "schema.runtime.execute", `"review":true`, `"target":"shop"`, `"line":6`} {
		if !strings.Contains(string(calls), expected) {
			t.Fatalf("调用报告缺少 %s: %s", expected, calls)
		}
	}
	if strings.Contains(string(calls), "unused.test") {
		t.Fatal("报告计入测试文件")
	}
}
