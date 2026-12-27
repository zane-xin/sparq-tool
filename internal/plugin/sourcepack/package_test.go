package sourcepack

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/zane-xin/sparq-tool/internal/plugin/manifest"
)

func TestCreateBuildsSourceArchiveAndExcludesLocalFiles(t *testing.T) {
	root := createPluginSource(t)
	writePluginFile(t, root, "internal/service.go", "package internal\n")
	writePluginFile(t, root, "frontend/src/main.ts", "export {}\n")
	writePluginFile(t, root, "frontend/dist/entry.js", "built\n")
	writePluginFile(t, root, "frontend/node_modules/pkg/index.js", "dependency\n")
	writePluginFile(t, root, ".env", "SECRET=value\n")
	writePluginFile(t, root, "runtime.sqlite", "database\n")

	result, err := Create(Options{SourceDir: root, OutputDir: t.TempDir(), Calls: []byte(`{"calls":[]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if result.Code != "cms" || result.Version != "1.2.3" || len(result.SHA256) != 64 || result.SizeBytes == 0 {
		t.Fatalf("result = %+v", result)
	}
	entries := archiveEntries(t, result.ArchivePath)
	want := []string{"cms/bootstrap.go", "cms/frontend/src/main.ts", "cms/go.mod", "cms/internal/service.go", "cms/manifest/manifest.go", "cms/plugin.json", "cms/release/calls.json"}
	if strings.Join(entries, ",") != strings.Join(want, ",") {
		t.Fatalf("archive entries = %v, want %v", entries, want)
	}
}

func TestCreateRejectsStaleGeneratedBindings(t *testing.T) {
	root := createPluginSource(t)
	writePluginFile(t, root, "bootstrap/register.go", testRegister)
	writePluginFile(t, root, "bootstrap/registry_gen.go", "package bootstrap\n")
	_, err := Create(Options{SourceDir: root, OutputDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "已过期") {
		t.Fatalf("Create() error = %v", err)
	}
}

func TestFingerprintTracksSourcesButIgnoresGeneratedOutputs(t *testing.T) {
	root := createPluginSource(t)
	writePluginFile(t, root, "frontend/src/main.ts", "export const version = 1\n")
	writePluginFile(t, root, "bootstrap/registry_gen.go", "generated one\n")
	writePluginFile(t, root, "frontend/artifact.json", `{"generated":1}`)
	writePluginFile(t, root, "frontend/dist/entry.js", "built one\n")
	writePluginFile(t, root, "release/cms.tar.gz", "package one\n")
	first, err := Fingerprint(root)
	if err != nil {
		t.Fatal(err)
	}
	writePluginFile(t, root, "bootstrap/registry_gen.go", "generated two\n")
	writePluginFile(t, root, "frontend/artifact.json", `{"generated":2}`)
	writePluginFile(t, root, "frontend/dist/entry.js", "built two\n")
	writePluginFile(t, root, "release/cms.tar.gz", "package two\n")
	generatedChanged, err := Fingerprint(root)
	if err != nil || generatedChanged.SHA256 != first.SHA256 {
		t.Fatalf("generated output fingerprint = %+v, %v, want %s", generatedChanged, err, first.SHA256)
	}
	writePluginFile(t, root, "plugin.json", strings.Replace(testManifest, "1.2.3", "1.2.4", 1))
	manifestChanged, err := Fingerprint(root)
	if err != nil || manifestChanged.SHA256 == first.SHA256 {
		t.Fatalf("plugin.json 版本变更后仍沿用先前的源码摘要：%v，%v", manifestChanged, err)
	}
	writePluginFile(t, root, "plugin.json", testManifest)
	writePluginFile(t, root, "frontend/src/main.ts", "export const version = 2\n")
	sourceChanged, err := Fingerprint(root)
	if err != nil || sourceChanged.SHA256 == first.SHA256 {
		t.Fatalf("source fingerprint = %+v, %v, old %s", sourceChanged, err, first.SHA256)
	}
}

func TestCreateRejectsSymlink(t *testing.T) {
	root := createPluginSource(t)
	if err := os.Symlink(filepath.Join(root, "plugin.json"), filepath.Join(root, "linked.json")); err != nil {
		t.Fatal(err)
	}
	_, err := Create(Options{SourceDir: root, OutputDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("Create() error = %v", err)
	}
}

func TestCreateAppliesSparqIgnoreWithoutExposingProtectedFiles(t *testing.T) {
	root := createPluginSource(t)
	writePluginFile(t, root, "go.sum", "dependency checksum\n")
	writePluginFile(t, root, "sparq.build.yaml", "version: 1\n")
	writePluginFile(t, root, "bootstrap/register.go", testRegister)
	bindings, err := manifest.GenerateGo(manifest.GoGenerateOptions{ManifestPath: filepath.Join(root, "plugin.json")})
	if err != nil {
		t.Fatal(err)
	}
	if err := manifest.WriteGo(bindings); err != nil {
		t.Fatal(err)
	}
	writePluginFile(t, root, "docs/public.md", "public\n")
	writePluginFile(t, root, "docs/private.md", "private\n")
	writePluginFile(t, root, "cache/generated.txt", "generated\n")
	writePluginFile(t, root, ".npmrc", "//registry.example.test/:_authToken=secret\n")
	writePluginFile(t, root, "deploy/private.key", "secret\n")
	writePluginFile(t, root, ".sparqignore", "docs/**\n!docs/public.md\ncache/\nplugin.json\nbootstrap.go\nbootstrap/registry_gen.go\ngo.sum\nsparq.build.yaml\n!.npmrc\n")

	result, err := Create(Options{SourceDir: root, OutputDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	entries := archiveEntries(t, result.ArchivePath)
	want := []string{"cms/.sparqignore", "cms/bootstrap.go", "cms/bootstrap/register.go", "cms/bootstrap/registry_gen.go", "cms/docs/public.md", "cms/go.mod", "cms/go.sum", "cms/manifest/manifest.go", "cms/plugin.json", "cms/sparq.build.yaml"}
	if strings.Join(entries, ",") != strings.Join(want, ",") {
		t.Fatalf("archive entries = %v, want %v", entries, want)
	}
}

func TestCreateRejectsSymlinkedSparqIgnore(t *testing.T) {
	root := createPluginSource(t)
	rules := filepath.Join(t.TempDir(), "rules")
	if err := os.WriteFile(rules, []byte("cache/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rules, filepath.Join(root, ".sparqignore")); err != nil {
		t.Fatal(err)
	}
	_, err := Create(Options{SourceDir: root, OutputDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), ".sparqignore 必须是普通文件") {
		t.Fatalf("Create() error = %v", err)
	}
}

func TestCreateRejectsInvalidSparqIgnoreRule(t *testing.T) {
	root := createPluginSource(t)
	writePluginFile(t, root, ".sparqignore", "../outside\n")
	_, err := Create(Options{SourceDir: root, OutputDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), ".sparqignore") || !strings.Contains(err.Error(), "路径模式无效") {
		t.Fatalf("Create() error = %v", err)
	}
}

func TestParseIgnoreRuleKeepsEscapedNegationLiteral(t *testing.T) {
	rule, included, err := parseIgnoreRule(`\!important.txt`)
	if err != nil || !included || rule.negated || rule.pattern != "!important.txt" {
		t.Fatalf("rule = %+v, included = %v, error = %v", rule, included, err)
	}
}

func TestIgnoreMatcherKeepsManifestReferencedFiles(t *testing.T) {
	rule, included, err := parseIgnoreRule("schema/**")
	if err != nil || !included {
		t.Fatal(err)
	}
	matcher := ignoreMatcher{rules: []ignoreRule{rule}, required: requiredSourcePaths([]string{"schema/cms.documents.schema.json"})}
	if matcher.excluded("schema/cms.documents.schema.json", false) {
		t.Fatal("Manifest 引用的 Schema 文件不能被 .sparqignore 排除")
	}
}

func archiveEntries(t *testing.T, archivePath string) []string {
	t.Helper()
	file, err := os.Open(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	var entries []string
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, header.Name)
	}
	sort.Strings(entries)
	return entries
}

func writePluginFile(t *testing.T, root, relative, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func createPluginSource(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writePluginFile(t, root, "plugin.json", testManifest)
	writePluginFile(t, root, "go.mod", "module example.com/cms\n\ngo 1.27\n")
	writePluginFile(t, root, "bootstrap.go", `package cms

import (
	"embed"
	"example.com/cms/manifest"
	"github.com/zane-xin/sparq-protocol/plugin"
)

//go:embed plugin.json
var declarations embed.FS

func Manifest() plugin.Manifest {
	return plugin.MustCompose(declarations, manifest.Compose)
}
`)
	writePluginFile(t, root, "manifest/manifest.go", `package manifest
import "github.com/zane-xin/sparq-protocol/plugin"
func Compose(base plugin.Manifest) (plugin.Manifest, error) {
	base.Runtime = plugin.RuntimeLocal
	return base, nil
}
`)
	return root
}

const testRegister = `package bootstrap
import "github.com/zane-xin/sparq-protocol/plugin"
func Register(runtime plugin.Runtime, declaration plugin.Manifest) error {
	return registerGenerated(runtime, declaration)
}
`

const testManifest = `{"code":"cms","name":"CMS","version":"1.2.3","protocol":{"range":">=0.1.0 <0.2.0"}}`
