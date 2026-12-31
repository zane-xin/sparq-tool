package scaffold

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-tool/internal/dev"
)

func TestInitPluginCreatesMinimalScaffoldInTargetDirectory(t *testing.T) {
	target := filepath.Join(t.TempDir(), "sparq-plugins-notification-email")
	got, err := initPlugin(pluginOptions{name: "notification-email", dir: target, runtimes: []string{"local", "remote"}})
	if err != nil {
		t.Fatalf("initPlugin failed: %v", err)
	}
	if got != target {
		t.Fatalf("target = %q, want %q", got, target)
	}
	for _, relative := range []string{
		"plugin.json",
		".sparqignore",
		"go.mod",
		"README.md",
		"bootstrap.go",
		"bootstrap/registry_gen.go",
		filepath.Join("bootstrap", "register.go"),
		filepath.Join("bootstrap", "instance.go"),
		filepath.Join("manifest", "manifest.go"),
		filepath.Join("cmd", "notification-email", "main.go"),
		DevExampleFileName,
	} {
		assertFileExists(t, target, relative)
	}
	for _, relative := range []string{
		"internal",
		"plugin.yaml",
		"manifest_gen.go",
		filepath.Join("app", "router"),
		filepath.Join("app", "web"),
		"plugins.dev.yaml",
		"sparq.dev.yaml",
		"frontend",
	} {
		assertPathNotExists(t, target, relative)
	}

	item := readMetadata(t, target)
	if item.Code != "notification-email" || item.Name != item.Code || item.Version != "0.1.0" || item.Protocol.Range != ">=0.1.0 <0.2.0" || len(item.Authors) != 0 {
		t.Fatalf("插件基础清单不符合协议 %v", item)
	}
	assertFileContains(t, target, ".sparqignore", "coverage/")
	assertFileContains(t, target, "README.md", "`authors` 表示插件发布者或维护者")
	assertFileContains(t, target, "README.md", "manifest generate plugin.json --check")
	assertFileExcludes(t, target, "README.md", ".hello", "GET /hello", "internal/register.go")
	assertFileContains(t, target, "go.mod", "module sparq.xin/sparq-plugins-notification-email")
	assertFileContains(t, target, "go.mod", "require github.com/zane-xin/sparq v0.25.0")
	assertFileContains(t, target, "go.mod", "require github.com/zane-xin/sparq-platform v0.25.0")
	assertFileContains(t, target, "go.mod", "require github.com/zane-xin/sparq-protocol v0.24.0")
	assertFileContains(t, target, "bootstrap.go", `"sparq.xin/sparq-plugins-notification-email/bootstrap"`)
	assertFileContains(t, target, "bootstrap.go", "//go:embed plugin.json\nvar declarations embed.FS")
	assertFileContains(t, target, "bootstrap.go", "return plugin.MustCompose(declarations, bootstrap.ComposeManifest)")
	assertFileContains(t, target, "bootstrap.go", "return bootstrap.Register(ctx, runtime, Manifest())")
	assertFileContains(t, target, filepath.Join("bootstrap", "register.go"), "return Instance{}, nil")
	assertFileContains(t, target, filepath.Join("bootstrap", "instance.go"), "plugin.BaseInstance")
	assertFileContains(t, target, filepath.Join("bootstrap", "instance.go"), "type Instance struct")
	assertFileContains(t, target, filepath.Join("manifest", "manifest.go"), "func Compose(base plugin.Manifest) (plugin.Manifest, error)")
	assertFileExcludes(t, target, filepath.Join("manifest", "manifest.go"), "EntryManifest", "ProvideSpec", ".hello")
	assertFileContains(t, target, "bootstrap/registry_gen.go", `"sparq.xin/sparq-plugins-notification-email/manifest"`)
	assertFileContains(t, target, "bootstrap/registry_gen.go", "func ComposeManifest(base plugin.Manifest) (plugin.Manifest, error)")
	assertFileContains(t, target, "bootstrap/registry_gen.go", ".Compose(base)")
	assertFileContains(t, target, filepath.Join("cmd", "notification-email", "main.go"), "remoteplugin.NewRunner")
	assertFileContains(t, target, filepath.Join("cmd", "notification-email", "main.go"), "OpenResources: platformplugin.OpenResources")
	assertFileExcludes(t, target, DevExampleFileName, "component: backend")
}

func TestInitPluginRequiresCode(t *testing.T) {
	_, err := initPlugin(pluginOptions{dir: filepath.Join(t.TempDir(), "cms")})
	if err == nil || !strings.Contains(err.Error(), "插件 code 不能为空") {
		t.Fatalf("expected missing code error, got %v", err)
	}
}

func TestInitPluginRefusesExistingTargetDirectory(t *testing.T) {
	target := filepath.Join(t.TempDir(), "cms")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	_, err := initPlugin(pluginOptions{name: "cms", dir: target})
	if err == nil || !strings.Contains(err.Error(), "插件目标目录已存在") {
		t.Fatalf("expected existing target error, got %v", err)
	}
}

func TestInitPluginExplicitCodeOverridesDirectoryName(t *testing.T) {
	target := filepath.Join(t.TempDir(), "custom-directory")
	if _, err := initPlugin(pluginOptions{name: "catalog", dir: target}); err != nil {
		t.Fatalf("initPlugin failed: %v", err)
	}
	assertFileContains(t, target, "plugin.json", `"code": "catalog"`)
	assertFileContains(t, target, "go.mod", "module sparq.xin/sparq-plugins-catalog")
	assertFileContains(t, target, "manifest/manifest.go", "plugin.RuntimeBoth")
	assertFileExists(t, target, filepath.Join("cmd", "catalog", "main.go"))
}

func TestInitPluginUsesExplicitMetadataAndModule(t *testing.T) {
	target := filepath.Join(t.TempDir(), "cms")
	if _, err := initPlugin(pluginOptions{
		name: "cms", title: `内容 "CMS" {{ .Name }}`, dir: target, module: "example.com/acme/cms",
	}); err != nil {
		t.Fatalf("initPlugin failed: %v", err)
	}
	item := readMetadata(t, target)
	if item.Name != `内容 "CMS" {{ .Name }}` || item.Description != item.Name+" 插件。" {
		t.Fatalf("插件标题或描述发生变化 %v", item)
	}
	assertFileContains(t, target, "go.mod", "module example.com/acme/cms")
	assertFileContains(t, target, "bootstrap/registry_gen.go", `"example.com/acme/cms/manifest"`)
}

func TestInitPluginRefusesToOverwriteExistingFile(t *testing.T) {
	target := filepath.Join(t.TempDir(), "cms")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	pluginJSON := filepath.Join(target, "plugin.json")
	if err := os.WriteFile(pluginJSON, []byte("existing\n"), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	_, err := initPlugin(pluginOptions{name: "cms", dir: target})
	if err == nil || !strings.Contains(err.Error(), "不会覆盖") {
		t.Fatalf("expected overwrite error, got %v", err)
	}
	content, readErr := os.ReadFile(pluginJSON)
	if readErr != nil || string(content) != "existing\n" {
		t.Fatalf("existing file changed: content=%q err=%v", content, readErr)
	}
	assertPathNotExists(t, target, "go.mod")
}

func TestInitPluginOnlyGeneratesDeclaredRuntimeEntries(t *testing.T) {
	root := t.TempDir()
	localTarget := filepath.Join(root, "local-only")
	if _, err := initPlugin(pluginOptions{name: "local-only", dir: localTarget, runtimes: []string{"local"}}); err != nil {
		t.Fatalf("init local plugin failed: %v", err)
	}
	assertPathNotExists(t, localTarget, filepath.Join("cmd", "local-only", "main.go"))
	assertPathNotExists(t, localTarget, DevExampleFileName)
	assertFileContains(t, localTarget, filepath.Join("manifest", "manifest.go"), "plugin.RuntimeLocal")
	assertFileExcludes(t, localTarget, filepath.Join("manifest", "manifest.go"), "plugin.RuntimeRemote")

	httpTarget := filepath.Join(root, "http-only")
	if _, err := initPlugin(pluginOptions{name: "http-only", dir: httpTarget, runtimes: []string{"remote"}}); err != nil {
		t.Fatalf("init http plugin failed: %v", err)
	}
	assertFileExists(t, httpTarget, filepath.Join("cmd", "http-only", "main.go"))
	assertFileContains(t, httpTarget, filepath.Join("manifest", "manifest.go"), "plugin.RuntimeRemote")
	assertFileExcludes(t, httpTarget, filepath.Join("manifest", "manifest.go"), "plugin.RuntimeLocal")
}

func TestInitPluginWithFrontendStandalone(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "cms")
	if _, err := initPlugin(pluginOptions{
		name: "cms", title: `内容 "CMS"`, dir: target, runtimes: []string{"local"}, components: []string{"go", "frontend"},
	}); err != nil {
		t.Fatalf("initPlugin failed: %v", err)
	}
	assertFileExists(t, target, filepath.Join("frontend", "index.html"))
	assertFileContains(t, target, filepath.Join("frontend", "vite.config.ts"), "base: command === 'serve' ? '/plugins/cms/' : './'")
	assertFileContains(t, target, "sparq.build.yaml", "package_manager: pnpm")
	assertFileExcludes(t, target, "manifest/manifest.go", "Component")
	assertFileContains(t, target, "frontend/manifest.json", "host_api")
	assertFileContains(t, target, "bootstrap.go", "//go:embed plugin.json frontend/*.json\nvar declarations embed.FS")
	assertFileExcludes(t, target, "bootstrap/registry_gen.go", "runtime_profile")
	assertPathNotExists(t, target, "manifest_gen.go")
	assertPathNotExists(t, target, filepath.Join("frontend", "admin", "index.html"))
	assertPathNotExists(t, target, filepath.Join("frontend", "summary", "index.html"))
}

func TestInitPluginFrontendDoesNotRequireWorkspace(t *testing.T) {
	target := filepath.Join(t.TempDir(), "cms")
	if _, err := initPlugin(pluginOptions{
		name: "cms", dir: target, components: []string{"go", "frontend"},
	}); err != nil {
		t.Fatalf("expected standalone frontend plugin to initialize, got %v", err)
	}
	assertFileExists(t, target, filepath.Join("frontend", "package.json"))
}

func TestAddFrontendToExistingPlugin(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "cms")
	if _, err := initPlugin(pluginOptions{name: "cms", dir: target, runtimes: []string{"local"}}); err != nil {
		t.Fatalf("initPlugin failed: %v", err)
	}
	original := readScaffoldFile(t, target, "bootstrap.go") + "\n//go:embed plugin.json\nvar extra embed.FS\n"
	writeScaffoldFile(t, target, "bootstrap.go", original)
	if err := os.Remove(filepath.Join(target, "bootstrap", "registry_gen.go")); err != nil {
		t.Fatal(err)
	}
	frontend, err := AddFrontend(FrontendAddOptions{Dir: target})
	if err != nil {
		t.Fatalf("AddFrontend failed: %v", err)
	}
	if frontend != filepath.Join(target, "frontend") {
		t.Fatalf("frontend = %q", frontend)
	}
	assertFileExists(t, target, filepath.Join("frontend", "package.json"))
	assertFileContains(t, target, filepath.Join("frontend", "package.json"), `"@sparqjs/plugin-sdk": "^0.15.0"`)
	assertFileExcludes(t, target, "manifest/manifest.go", "Frontend")
	assertFileContains(t, target, "frontend/manifest.json", "host_api")
	expected := strings.Replace(original, "//go:embed plugin.json", "//go:embed plugin.json frontend/*.json", 1)
	if readScaffoldFile(t, target, "bootstrap.go") != expected {
		t.Fatal("添加前端应只更新 declarations 的嵌入指令")
	}
	assertFileExcludes(t, target, "bootstrap/registry_gen.go", "runtime_profile")
	assertPathNotExists(t, target, "manifest_gen.go")
}

func TestAddFrontendRollsBackBootstrapOnRegistryConflict(t *testing.T) {
	root := t.TempDir()
	createTestPlugin(t, root, "cms", "cms")
	target := filepath.Join(root, "cms")
	original := readScaffoldFile(t, target, "bootstrap.go")
	const registry = "package bootstrap\n// 手工维护的注册表。\n"
	writeScaffoldFile(t, target, "bootstrap/registry_gen.go", registry)
	if err := os.Mkdir(filepath.Join(target, "frontend"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFrontend(FrontendAddOptions{Dir: target}); err == nil || !strings.Contains(err.Error(), "registry_gen.go") {
		t.Fatalf("应拒绝覆盖已有注册表，得到 %v", err)
	}
	if readScaffoldFile(t, target, "bootstrap.go") != original || readScaffoldFile(t, target, "bootstrap/registry_gen.go") != registry {
		t.Fatal("写入注册表失败后未恢复原有入口和绑定")
	}
	if files, err := os.ReadDir(filepath.Join(target, "frontend")); err != nil || len(files) != 0 {
		t.Fatalf("原有空目录未恢复 %v %v", files, err)
	}
	assertPathNotExists(t, target, "sparq.build.yaml")
}

func TestAddFrontendPreservesCustomBootstrap(t *testing.T) {
	root := t.TempDir()
	createTestPlugin(t, root, "cms", "cms")
	target := filepath.Join(root, "cms")
	original := strings.Replace(readScaffoldFile(t, target, "bootstrap.go"), "//go:embed plugin.json", "//go:embed *.json", 1)
	writeScaffoldFile(t, target, "bootstrap.go", original)
	if _, err := AddFrontend(FrontendAddOptions{Dir: target}); err == nil || !strings.Contains(err.Error(), "go:embed") {
		t.Fatalf("自定义嵌入指令应提示手工处理，得到 %v", err)
	}
	if readScaffoldFile(t, target, "bootstrap.go") != original {
		t.Fatal("添加前端改写了自定义入口")
	}
	assertPathNotExists(t, target, "frontend")
	assertPathNotExists(t, target, "sparq.build.yaml")
}

func TestAddFrontendRefusesNonEmptyFrontend(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "cms")
	if _, err := initPlugin(pluginOptions{name: "cms", dir: target}); err != nil {
		t.Fatalf("initPlugin failed: %v", err)
	}
	frontendDir := filepath.Join(target, "frontend")
	if err := os.MkdirAll(frontendDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frontendDir, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFrontend(FrontendAddOptions{Dir: target}); err == nil || !strings.Contains(err.Error(), "前端目录非空") {
		t.Fatalf("expected non-empty frontend error, got %v", err)
	}
	assertPathNotExists(t, target, filepath.Join("manifest", "frontend.go"))
}

func TestAddFrontendRefusesExistingFrontendDeclarationWithoutChanges(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "cms")
	if _, err := initPlugin(pluginOptions{name: "cms", dir: target}); err != nil {
		t.Fatalf("initPlugin failed: %v", err)
	}
	manifestPath := filepath.Join(target, "manifest", "manifest.go")
	content, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	content = append(content, []byte("\nfunc withFrontend(base *plugin.Manifest){base.Frontend = nil}\n")...)
	if err := os.WriteFile(manifestPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFrontend(FrontendAddOptions{Dir: target}); err == nil || !strings.Contains(err.Error(), "已包含前端声明") {
		t.Fatalf("expected existing declaration error, got %v", err)
	}
	assertPathNotExists(t, target, "frontend")
}

func TestInitPluginHTTPCreatesStaticDevelopmentExample(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sparq-app"), 0o755); err != nil {
		t.Fatalf("MkdirAll sparq-app failed: %v", err)
	}
	target := filepath.Join(root, "cms")
	if _, err := initPlugin(pluginOptions{name: "cms", dir: target, runtimes: []string{"remote"}}); err != nil {
		t.Fatalf("initPlugin failed: %v", err)
	}
	assertFileExists(t, target, DevExampleFileName)
	assertPathNotExists(t, target, "plugins.dev.yaml")
	assertPathNotExists(t, target, "sparq.dev.yaml")
	assertFileContains(t, target, DevExampleFileName, "id: your-plugin-code")
	assertFileContains(t, target, DevExampleFileName, "manifest: plugin.json")
	assertFileContains(t, target, DevExampleFileName, "所有相对路径均以当前配置文件所在目录为基准")
	assertFileExcludes(t, target, DevExampleFileName, "../../sparq-app", "../../packages/sparq-protocol", "../../bin/sparq-tool")
}

func TestInitPluginCopiesSameDevelopmentExampleForEveryHTTPPlugin(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "catalog")
	second := filepath.Join(root, "reports")
	if _, err := initPlugin(pluginOptions{name: "catalog", dir: first, runtimes: []string{"remote"}}); err != nil {
		t.Fatalf("init catalog plugin failed: %v", err)
	}
	if _, err := initPlugin(pluginOptions{name: "reports", dir: second, runtimes: []string{"remote"}}); err != nil {
		t.Fatalf("init reports plugin failed: %v", err)
	}
	firstContent, err := os.ReadFile(filepath.Join(first, DevExampleFileName))
	if err != nil {
		t.Fatal(err)
	}
	secondContent, err := os.ReadFile(filepath.Join(second, DevExampleFileName))
	if err != nil {
		t.Fatal(err)
	}
	if string(firstContent) != string(secondContent) || string(firstContent) != sparqDevExampleTemplate {
		t.Fatal("development example must be copied without plugin-specific rendering")
	}
	config, err := dev.LoadConfig(filepath.Join(first, DevExampleFileName))
	if err != nil {
		t.Fatalf("development example is not a valid dev config: %v", err)
	}
	if config.Plugin.ID != "your-plugin-code" || config.Frontend.URL == "" {
		t.Fatalf("unexpected development example config: %#v", config)
	}
	if plan := dev.NewPlan(config, dev.Options{}); plan.FrontendEnabled {
		t.Fatal("development example must not enable frontend before it is configured")
	}
}

func TestParseRuntimes(t *testing.T) {
	runtimes, err := ParseRuntimes("both")
	if err != nil {
		t.Fatalf("ParseRuntimes failed: %v", err)
	}
	if strings.Join(runtimes, ",") != "local,remote" {
		t.Fatalf("unexpected runtimes: %#v", runtimes)
	}
	defaults, err := ParseRuntimes("")
	if err != nil || strings.Join(defaults, ",") != "local,remote" {
		t.Fatalf("default runtimes = %#v, err = %v", defaults, err)
	}
	if _, err := ParseRuntimes("lua"); err == nil {
		t.Fatal("expected unsupported runtime error")
	}
	if _, err := initPlugin(pluginOptions{name: "cms", dir: filepath.Join(t.TempDir(), "cms"), runtimes: []string{"lua"}}); err == nil {
		t.Fatal("expected Plugin API to reject unsupported runtime")
	}
}

func TestParseComponents(t *testing.T) {
	components, err := ParseComponents("go,frontend")
	if err != nil {
		t.Fatalf("ParseComponents failed: %v", err)
	}
	if strings.Join(components, ",") != "go,frontend" {
		t.Fatalf("unexpected components: %#v", components)
	}
	if _, err := ParseComponents("frontend"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseComponents("go,lua"); err == nil {
		t.Fatal("expected unsupported component error")
	}
	if _, err := initPlugin(pluginOptions{name: "cms", dir: filepath.Join(t.TempDir(), "cms"), components: []string{"go", "lua"}}); err == nil {
		t.Fatal("expected Plugin API to reject unsupported component")
	}
}

func readMetadata(t *testing.T, root string) plugin.PackageMetadata {
	t.Helper()
	data := readScaffoldFile(t, root, "plugin.json")
	var item plugin.PackageMetadata
	if err := json.Unmarshal([]byte(data), &item, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	return item
}

func assertFileExists(t *testing.T, root string, relative string) {
	t.Helper()
	info, err := os.Stat(filepath.Join(root, relative))
	if err != nil || info.IsDir() {
		t.Fatalf("expected file %s: info=%v err=%v", relative, info, err)
	}
}

func assertPathNotExists(t *testing.T, root string, relative string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, relative)); !os.IsNotExist(err) {
		t.Fatalf("expected %s not to exist: %v", relative, err)
	}
}

func assertFileContains(t *testing.T, root string, relative string, expected string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, relative))
	if err != nil {
		t.Fatalf("ReadFile %s failed: %v", relative, err)
	}
	if !strings.Contains(string(content), expected) {
		t.Fatalf("%s does not contain %q", relative, expected)
	}
}

func assertFileExcludes(t *testing.T, root string, relative string, forbidden ...string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, relative))
	if err != nil {
		t.Fatalf("ReadFile %s failed: %v", relative, err)
	}
	for _, value := range forbidden {
		if strings.Contains(string(content), value) {
			t.Fatalf("%s unexpectedly contains %q", relative, value)
		}
	}
}

func TestAddFrontendUsesExistingManifestAndRejectsAmbiguity(t *testing.T) {
	target := filepath.Join(t.TempDir(), "reports")
	if _, err := initPlugin(pluginOptions{name: "reports", dir: target, runtimes: []string{"local"}}); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(target, "app", "manifest")
	if err := os.MkdirAll(filepath.Dir(legacy), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(target, "manifest"), legacy); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(target, "manifest"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFrontend(FrontendAddOptions{Dir: target}); err == nil || !strings.Contains(err.Error(), "同时包含") {
		t.Fatalf("应拒绝重复清单，得到 %v", err)
	}
	assertPathNotExists(t, target, "frontend")
	assertPathNotExists(t, target, filepath.Join("app", "manifest", "frontend.go"))
	if err := os.Remove(filepath.Join(target, "manifest")); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFrontend(FrontendAddOptions{Dir: target}); err == nil || !strings.Contains(err.Error(), "移至") {
		t.Fatalf("旧目录必须迁移: %v", err)
	}
}

func TestFrontendOnlyDevelopmentDoesNotRequireRunner(t *testing.T) {
	root, err := Plugin(PluginOptions{Dir: filepath.Join(t.TempDir(), "editor"), Name: "editor", Components: []string{"frontend"}})
	if err != nil {
		t.Fatal(err)
	}
	if item := readMetadata(t, root); item.Code != "editor" {
		t.Fatalf("纯前端插件编码无效 %v", item)
	}
	for _, path := range []string{"plugin.yaml", "go.mod", "bootstrap.go", "manifest_gen.go", "bootstrap", "cmd", "manifest"} {
		assertPathNotExists(t, root, path)
	}
	cfg, err := dev.LoadConfig(filepath.Join(root, DevExampleFileName))
	if err != nil {
		t.Fatal(err)
	}
	plan := dev.NewPlan(cfg, dev.Options{})
	if err := plan.Validate(); err != nil || plan.PluginID != "editor" || plan.PluginCommand != "" || !plan.FrontendEnabled {
		t.Fatalf("纯前端联调计划 %+v %v", plan, err)
	}
}
