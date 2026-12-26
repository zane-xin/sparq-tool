package manifest

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zane-xin/sparq-protocol/plugin"
)

const baseManifest = `apiVersion: sparq.io/v1
kind: Plugin
metadata: {id: demo, code: demo, name: Demo, version: 1.0.0}
sparq: {protocol: ">=0.1.0 <0.2.0"}
`

func TestLoadOnlyPackageInformation(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "plugin.yaml")
	for _, spec := range []string{"depends_on: [shop]", "runtime: {supported: [local]}", "config_schema: {}", "lifecycle: {}", "components: []", "requires: {}", "provides: {}", "contributions: {}"} {
		writeFile(t, path, baseManifest+"spec: {"+spec+"}\n")
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "spec") {
			t.Fatalf("不能在基础 YAML 中声明 %s: %v", spec, err)
		}
	}
	for _, change := range [][2]string{{"code: demo", "code: other"}, {"1.0.0", "''"}, {"name: Demo", "name: ''"}, {">=0.1.0 <0.2.0", "bad"}, {"kind: Plugin", "other: unknown"}} {
		writeFile(t, path, strings.Replace(baseManifest, change[0], change[1], 1))
		if _, err := Load(path); err == nil {
			t.Fatalf("应拒绝 %s", change[1])
		}
	}
	writeFile(t, path, baseManifest)
	item, err := Load(path)
	if err != nil || item.HasFrontend() || item.Metadata.Code != "demo" {
		t.Fatalf("包信息 %v %v", item, err)
	}
}

func TestGoManifestComposeAndStaticFrontend(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "plugin.yaml")
	writeFile(t, path, baseManifest)
	writeFile(t, filepath.Join(root, "bootstrap.go"), "package demo")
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
	if !bytes.Contains(out.Content, []byte("pluginmanifest.Compose(value)")) || !bytes.Contains(out.Content, []byte("demo.editor")) || !bytes.Contains(out.Content, []byte("frontend.mjs")) {
		t.Fatal(string(out.Content))
	}
	if err := WriteGo(out); err != nil {
		t.Fatal(err)
	}
	same, err := GenerateGo(opts)
	if err != nil || !bytes.Equal(out.Content, same.Content) {
		t.Fatalf("生成不确定 %v", err)
	}
	if err := CheckGo(same); err != nil {
		t.Fatal(err)
	}
	writeFile(t, artifactPath, `{"version":"0.1.0-123457","entry":"frontend.mjs","files":{"frontend.mjs":"changed"}}`)
	updated, err := GenerateGo(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckGo(updated); err == nil || !strings.Contains(err.Error(), "过期") {
		t.Fatalf("产物变化需要重新生成 %v", err)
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
