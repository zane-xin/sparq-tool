package scaffold

const goModTemplate = `module {{ .Module }}

go 1.27.0

require github.com/zane-xin/sparq v0.16.0
require github.com/zane-xin/sparq-protocol v0.16.0
{{ if .HasHTTP }}require github.com/zane-xin/sparq-platform v0.16.0
{{ end }}
`

const buildConfigTemplate = `version: 1

go:
  optimization: size

frontend:
  package_manager: pnpm
  script: build
  output: dist
`

const sourceIgnoreTemplate = `# 这里的规则会在 plugin publish 生成审核源码包时生效。
.DS_Store
.idea/
.vscode/
coverage/
tmp/
`

const readmeTemplate = `# {{ .Title }}

该插件由 ` + "`sparq-tool plugin init`" + ` 生成。

- ` + "`plugin.json`" + ` 只保存插件身份、介绍和协议兼容范围。
- ` + "`authors`" + ` 表示插件发布者或维护者，每项填写 ` + "`name`" + ` 和可选的 ` + "`email`" + `。插件文档地址可填在 ` + "`docs_url`" + `。
{{ if .HasGo }}- ` + "`manifest/manifest.go`" + ` 通过固定的 ` + "`Compose`" + ` 函数组合运行配置和业务声明。按需将能力、站点指令和事件分别放入 ` + "`manifest/caps.go`" + `、` + "`manifest/directive.go`" + ` 和 ` + "`manifest/event.go`" + `。
- ` + "`bootstrap.go`" + ` 嵌入基础清单，提供 Manifest 入口，并将实例装配委托给 ` + "`bootstrap`" + `。
- ` + "`bootstrap/registry_gen.go`" + ` 由 Tool 根据声明和方法签名生成。修改绑定后运行 ` + "`sparq-tool manifest generate`" + `。
- ` + "`bootstrap/register.go`" + ` 是插件运行时装配入口。按真实能力在这里构造服务，并注册 Provider 或 Route。
- ` + "`bootstrap/instance.go`" + ` 保存需要跨生命周期阶段复用的依赖；初始实例只实现协议要求的启动和停止方法。
{{ end }}{{ if .HasFrontend }}- ` + "`frontend/`" + ` 提供统一的 ` + "`/plugins/{{ .Name }}/`" + ` 管理前端入口。
{{ end }}
## 校验

` + "```bash" + `
sparq-tool manifest validate plugin.json
{{ if .HasGo }}sparq-tool manifest generate plugin.json --check
go mod tidy
go test ./...
{{ end }}{{ if .HasFrontend }}pnpm --dir frontend install
{{ end }}st plugin build --target all
` + "```" + `
{{ if .HasHTTP }}
## 联调

` + "`sparq.dev.example.yaml`" + ` 是配置模板，不包含对当前仓库目录的假设。根据注释调整宿主、插件和前端参数后，将它另存为实际开发配置：

` + "```bash" + `
cp sparq.dev.example.yaml sparq.dev.yaml
sparq-tool dev --file sparq.dev.yaml
` + "```" + `

` + "`plugin.secret`" + ` 必须与宿主插件配置中的凭证一致；示例值不得用于生产环境。
{{ end }}`

const bootstrapTemplate = `package {{ .PackageName }}

import (
	"context"
	"embed"

	"github.com/zane-xin/sparq-protocol/plugin"
	"{{ .Module }}/bootstrap"
)

const PluginCode = "{{ .Name }}"

//go:embed plugin.json{{ if .HasFrontend }} frontend/*.json{{ end }}
var declarations embed.FS

// Manifest 将嵌入的插件声明与 Go 中声明的运行能力组合为完整清单。
func Manifest() plugin.Manifest {
	return plugin.MustCompose(declarations, bootstrap.ComposeManifest)
}

// Register 将当前插件交给应用生命周期层装配。
func Register(ctx context.Context, runtime plugin.Runtime) (plugin.Instance, error) {
	return bootstrap.Register(ctx, runtime,Manifest())
}
`

const registerTemplate = `package bootstrap

import (
	"context"

	"github.com/zane-xin/sparq-protocol/plugin"
)

// Register 是插件唯一的运行时装配入口；新增能力时在这里按依赖顺序完成构造和注册。
func Register(_ context.Context, runtime plugin.Runtime, declaration plugin.Manifest) (plugin.Instance, error) {
 if err:=registerGenerated(runtime,declaration);err!=nil{return nil,err}
	return Instance{}, nil
}
`

const instanceTemplate = `package bootstrap

import "github.com/zane-xin/sparq-protocol/plugin"

// Instance 默认无需启动后台任务。新增自有资源时覆盖 Stop，兼顾 Start 前失败的清理。
type Instance struct{ plugin.BaseInstance }
`

const manifestModuleTemplate = `package manifest

import "github.com/zane-xin/sparq-protocol/plugin"

// Compose 只组合随版本发布的声明。业务不使用共享数据库时可移除 Database。
func Compose(base plugin.Manifest) (plugin.Manifest, error) {
 base.Runtime = {{ if and .HasLocal .HasHTTP }}plugin.RuntimeBoth{{ else if .HasHTTP }}plugin.RuntimeRemote{{ else }}plugin.RuntimeLocal{{ end }}
 base.Resources = plugin.Resources{Database:plugin.Required}
 {{ if .Operations }}base.Lifecycle.Operations = []plugin.LifecyclePhase{ {{ range .Operations }}plugin.Phase{{ . }},{{ end }} }{{ end }}
 return base,plugin.ValidateManifest(base)
}
`

const frontendBuildConfigTemplate = `version: 1
frontend:
  package_manager: pnpm
  script: build
  output: dist
`

const frontendDevExample = `# 复制为 sparq.dev.yaml，填写实际宿主地址、开发令牌密钥和插件编码。
app:
  endpoint: http://127.0.0.1:19090
  dev_secret: replace-with-host-dev-token-secret
plugin:
  id: {{ .Name }}
frontend:
  cwd: frontend
  command: pnpm dev
`

const remoteMainTemplate = `package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/zane-xin/sparq-platform/plugin/executor"
 "github.com/zane-xin/sparq-protocol/remoteconfig"
	"github.com/zane-xin/sparq-protocol/remoteplugin"
	{{ .PackageName }} {{ printf "%q" .Module }}
	platformplugin "github.com/zane-xin/sparq-platform/plugin"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	config := remoteconfig.Load(remoteconfig.Options{Prefix: "{{ .EnvPrefix }}", SharedPrefix: "SPARQ"})
	runner, err := remoteplugin.NewRunner(remoteplugin.RunnerOptions{
 WithRequest:executor.WithRequest,
		Manifest: {{ .PackageName }}.Manifest(), OpenResources:platformplugin.OpenResources,
		Addr:     config.String(remoteconfig.Addr),
		Runtime: remoteplugin.Options{
			AppURL: config.String(remoteconfig.AppURL), BaseURL: config.String(remoteconfig.BaseURL),
			PluginID: {{ .PackageName }}.PluginCode,
			Secret: config.String(remoteconfig.Secret), Config: config,
		},
	})
	if err != nil {
		panic(err)
	}
	if err := runner.RunPlugin(ctx, {{ .PackageName }}.Register); err != nil {
   panic(err)
 }
}
`
