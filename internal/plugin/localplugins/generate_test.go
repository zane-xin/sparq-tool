package localplugins

import (
	"bytes"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-tool/internal/plugin/manifest"
)

func createIndexedPlugin(t *testing.T, root, name string, mode plugin.RuntimeKind) string {
	t.Helper()
	dir := filepath.Join(root, name)
	writeLocalPluginFile(t, filepath.Join(dir, "plugin.yaml"), "apiVersion: sparq.io/v1\nkind: Plugin\nmetadata: {id: "+name+", code: "+name+", name: Demo, version: 0.1.0}\nsparq: {protocol: '>=0.1.0 <0.2.0'}\n")
	writeLocalPluginFile(t, filepath.Join(dir, "go.mod"), "module example.com/"+name+"\n")
	writeLocalPluginFile(t, filepath.Join(dir, "bootstrap.go"), "package demo\n")
	writeLocalPluginFile(t, filepath.Join(dir, "manifest", "manifest.go"), `package manifest
 import _ "embed"
 import _ "example.com/shared"
 //go:embed resource.json
 var data []byte
 func Compose(a int)(int,error){panic("local list/sync 不能执行 Go")}
`)
	writeLocalPluginFile(t, filepath.Join(dir, "manifest", "resource.json"), "{}")
	generateLocalPluginManifest(t, filepath.Join(dir, "plugin.yaml"))
	if err := SaveIndex(dir, mode); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLocalIndexAndGeneratedAssembly(t *testing.T) {
	t.Setenv("GOWORK", "")
	root := t.TempDir()
	writeLocalPluginFile(t, filepath.Join(root, "go.work"), "use (\n ./forum\n ./echo\n ./cms\n ./shared\n)\n")
	writeLocalPluginFile(t, filepath.Join(root, "shared", "go.mod"), "module example.com/shared\n")
	shared := filepath.Join(root, "shared", "contract.go")
	writeLocalPluginFile(t, shared, "package shared\n")
	createIndexedPlugin(t, root, "forum", plugin.RuntimeLocal)
	createIndexedPlugin(t, root, "echo", plugin.RuntimeRemote)
	cms := createIndexedPlugin(t, root, "cms", plugin.RuntimeBoth)
	entries, err := Discover(DiscoverOptions{Root: root})
	if err != nil || len(entries) != 2 || entries[0].Code != "cms" || entries[1].Code != "forum" {
		t.Fatalf("发现结果 %v %v", entries, err)
	}
	result, err := Generate(GenerateOptions{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(result.Content), "cmsplugin.Register") || strings.Contains(string(result.Content), "echo") || strings.Contains(string(result.Content), "Component") {
		t.Fatal(string(result.Content))
	}
	if formatted, err := format.Source(result.Content); err != nil || !bytes.Equal(formatted, result.Content) {
		t.Fatalf("生成代码格式不稳定 %v", err)
	}
	if err := Write(result); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(cms, "manifest", "resource.json"), filepath.Join(cms, "manifest", "manifest.go"), filepath.Join(cms, "plugin.yaml"), shared, filepath.Join(root, "go.work")} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		writeLocalPluginFile(t, path, string(data)+"\n")
		if _, err := Discover(DiscoverOptions{Root: root}); err == nil || !strings.Contains(err.Error(), "st manifest generate") {
			t.Fatalf("修改 %s 后应拒绝过期索引: %v", path, err)
		}
		if _, err := Generate(GenerateOptions{Root: root}); err == nil {
			t.Fatalf("修改 %s 后应拒绝同步", path)
		}
		writeLocalPluginFile(t, path, string(data))
	}
	if err := os.Remove(filepath.Join(cms, indexPath)); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(GenerateOptions{Root: root}); err == nil || !strings.Contains(err.Error(), "cms") {
		t.Fatalf("缺少索引应定位插件 %v", err)
	}
	original, err := os.ReadFile(result.Output)
	if err != nil || !bytes.Equal(original, result.Content) {
		t.Fatalf("过期索引覆盖了原有装配 %v", err)
	}
}

func TestExplicitWorkFileTracksSharedModule(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, ".cache", "examples.work")
	t.Setenv("GOWORK", work)
	writeLocalPluginFile(t, work, "use (\n ../forum\n ../shared\n)\n")
	writeLocalPluginFile(t, filepath.Join(root, "shared", "go.mod"), "module example.com/shared\n")
	shared := filepath.Join(root, "shared", "contract.go")
	writeLocalPluginFile(t, shared, "package shared\n")
	createIndexedPlugin(t, root, "forum", plugin.RuntimeLocal)
	result, err := Generate(GenerateOptions{Root: root})
	if err != nil || len(result.Entries) != 1 || result.Entries[0].Code != "forum" {
		t.Fatalf("未按 GOWORK 装配论坛插件 %v %v", result.Entries, err)
	}
	writeLocalPluginFile(t, shared, "package shared\nconst Version = 2\n")
	if _, err := Discover(DiscoverOptions{Root: root}); err == nil || !strings.Contains(err.Error(), "st manifest generate") {
		t.Fatalf("共享模块变更后应拒绝使用过期索引 %v", err)
	}
}

func TestParseGoWorkUsePaths(t *testing.T) {
	paths, err := parseGoWorkUsePaths("use ./single\nuse (\n\t./plugins/cms\n\t\"./plugins/seo\"\n)\n")
	if err != nil {
		t.Fatalf("parseGoWorkUsePaths failed: %v", err)
	}
	if strings.Join(paths, ",") != "./single,./plugins/cms,./plugins/seo" {
		t.Fatalf("paths = %#v", paths)
	}
}

func writeLocalPluginFile(t *testing.T, path string, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
}

func generateLocalPluginManifest(t *testing.T, path string) {
	t.Helper()
	result, err := manifest.GenerateGo(manifest.GoGenerateOptions{ManifestPath: path})
	if err != nil {
		t.Fatalf("GenerateGo failed: %v", err)
	}
	if err := manifest.WriteGo(result); err != nil {
		t.Fatalf("WriteGo failed: %v", err)
	}
}
