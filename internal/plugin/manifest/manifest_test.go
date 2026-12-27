package manifest

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zane-xin/sparq-protocol/plugin"
)

const baseManifest = `{"code":"demo","name":"Demo","version":"1.0.0","protocol":{"range":">=0.1.0 <0.2.0"}}`

func TestLoadOnlyPackageInformation(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "plugin.json")
	for _, field := range []string{"id", "kind", "apiVersion", "metadata", "spec", "depends_on", "runtime", "lifecycle", "contributions", "entries", "frontend"} {
		writeFile(t, path, strings.TrimSuffix(baseManifest, "}")+`,"`+field+`":{}}`)
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), field) {
			t.Fatalf("基础声明不能包含 %s: %v", field, err)
		}
	}
	for _, change := range [][2]string{{"demo", "Bad Code"}, {"1.0.0", ""}, {"Demo", ""}, {">=0.1.0 <0.2.0", "bad"}} {
		writeFile(t, path, strings.Replace(baseManifest, change[0], change[1], 1))
		if _, err := Load(path); err == nil {
			t.Fatalf("应拒绝 %s", change[1])
		}
	}
	writeFile(t, path, baseManifest)
	item, err := Load(path)
	if err != nil || item.HasFrontend() || item.Code != "demo" {
		t.Fatalf("包信息 %v %v", item, err)
	}
	if m := item.ProtocolManifest(); m.Code != "demo" || m.ID != m.Code {
		t.Fatalf("插件身份不一致: %s, %s", m.ID, m.Code)
	}
}

func TestGoManifestComposeAndStaticFrontend(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "plugin.json")
	writeFile(t, path, baseManifest)
	writeFile(t, filepath.Join(root, "bootstrap.go"), "package demo")
	writeFile(t, filepath.Join(root, "bootstrap", "register.go"), "package bootstrap; func Register(){registerGenerated()}")
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/demo\n")
	writeFile(t, filepath.Join(root, "manifest", "manifest.go"), "package manifest")
	opts := GoGenerateOptions{ManifestPath: path}
	if _, err := GenerateGo(opts); err == nil || !strings.Contains(err.Error(), "Compose") {
		t.Fatalf("需要 Compose 函数: %v", err)
	}
	writeFile(t, filepath.Join(root, "manifest", "manifest.go"), `package manifest
 import "github.com/zane-xin/sparq-protocol/plugin"
 func Compose(base plugin.Manifest)(plugin.Manifest,error){base.Runtime=plugin.RuntimeBoth;return base,plugin.ValidateManifest(base)}`)
	writeFile(t, filepath.Join(root, "frontend", "src", "frontend.ts"), "export default {}")
	if _, err := GenerateGo(opts); err == nil || !strings.Contains(err.Error(), "manifest.json") {
		t.Fatalf("需要静态入口声明 %v", err)
	}
	frontendPath := filepath.Join(root, FrontendFileName)
	for _, source := range []string{`{"frontend":{"artifact":{}}}`, `{"version":"1.0.0"}`, `{"runtime":"local"}`, `{"frontend":{},"entries":[{"artifact":{}}]}`} {
		writeFile(t, frontendPath, source)
		if _, err := Load(path); err == nil {
			t.Fatalf("应拒绝前端声明 %s", source)
		}
	}
	writeFile(t, frontendPath, `{"frontend":{"host_api":"v1","runtime_profile":"admin-v1"},"entries":[{"name":"editor","title":"Editor","type":"component","sandbox":"trusted"}],"capabilities":[{"kind":"field-editor","entry":"editor","title":"Editor","code":"demo.editor"}]}`)
	opts.RequireFrontendArtifacts = true
	if _, err := GenerateGo(opts); err == nil || !strings.Contains(err.Error(), "artifact.json") {
		t.Fatalf("发布构建不能缺少产物 %v", err)
	}
	artifactPath := filepath.Join(root, "frontend", "artifact.json")
	writeFile(t, artifactPath, `{"version":"0.1.0-123456","entry":"frontend.mjs","files":{"other":"digest"}}`)
	if _, err := GenerateGo(opts); err == nil || !strings.Contains(err.Error(), "入口文件摘要") {
		t.Fatalf("缺少摘要 %v", err)
	}
	writeFile(t, artifactPath, `{"version":"0.1.0-123456","entry":"frontend.mjs","files":{"frontend.mjs":"digest"}}`)
	out, err := GenerateGo(opts)
	if err != nil {
		t.Fatal(err)
	}
	if out.Output != filepath.Join(root, "bootstrap", "registry_gen.go") {
		t.Fatalf("绑定生成位置错误: %s", out.Output)
	}
	if err := WriteGo(out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "manifest_gen.go")); !os.IsNotExist(err) {
		t.Fatalf("不应生成根清单代码: %v", err)
	}
	writeFile(t, artifactPath, `{"version":"0.1.0-123457","entry":"frontend.mjs","files":{"frontend.mjs":"changed"}}`)
	updated, err := GenerateGo(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckGo(updated); err != nil || !bytes.Equal(out.Content, updated.Content) {
		t.Fatalf("前端资源变动不应改变 Go 绑定: %v", err)
	}
}

func TestCloneFrontendDoesNotShareArtifactState(t *testing.T) {
	original := &plugin.FrontendManifest{Artifact: &plugin.FrontendArtifact{
		Styles: []string{"frontend.css"}, Files: map[string]string{"frontend.css": "sha256-style"},
		Icons: map[string]string{"article": "icons/article.svg"},
	}}
	cloned := cloneFrontend(original)
	cloned.Artifact.Styles[0] = "changed.css"
	cloned.Artifact.Files["frontend.css"] = "changed"
	cloned.Artifact.Icons["article"] = "changed.svg"
	if original.Artifact.Styles[0] != "frontend.css" || original.Artifact.Files["frontend.css"] != "sha256-style" || original.Artifact.Icons["article"] != "icons/article.svg" {
		t.Fatalf("cloneFrontend shared artifact state: %#v", original.Artifact)
	}
}

func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
