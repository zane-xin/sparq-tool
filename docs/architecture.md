# sparq-tool 代码架构

## 目标

`sparq-tool` 将命令行适配与可复用能力分开组织：

```text
cmd -> internal capabilities -> sparq-protocol / Go standard library
```

`cmd/` 负责命令树和终端交互，顶层 `internal/` 负责不依赖 Cobra 的本地工具能力。两层都属于 module 私有实现，不作为公开 Go API 承诺兼容性。

## 目录

```text
cmd/
  internal/                 私有 Cobra 命令适配器
  sparq-tool/               sparq-tool 二进制入口
  st/                       官网安装命令使用的短命令入口

internal/
  artifact/                 下载、checksum 和 signature
  dev/                      插件开发配置、计划与联调会话
  plugin/
    localplugins/           本地源码插件 Bundle 生成
    manifest/               读取 plugin.json 与前端声明，生成和校验 Go 绑定
    buildpipeline/          构建插件并校验和导出完整协议清单
    scaffold/               插件和前端脚手架
  process/                  本地进程操作
  release/
    build/                  app 构建
    packager/               插件主清单、引用文件与产物打包
  remote/
    builder/                远程构建服务客户端
    host/                   宿主安装与管理接口客户端
    marketplace/            marketplace 会话
  watch/                    文件监听、进程替换和失败重启
  workspace/                本地源码插件接入环境检查
```

## 分层规则

`cmd/internal` 可以包含：

- Cobra 命令构造和子命令装配。
- 参数、flag 和默认 CLI 值绑定。
- Ctrl+C、SIGTERM 等终端生命周期转换。
- 面向用户的计划、状态和结果输出。
- 尚未实现命令的占位提示。

顶层 `internal` 可以包含：

- 配置解析、默认值合并和执行计划校验。
- 文件、构建、打包、安装和工作区操作。
- watcher、进程控制、健康检查和开发编排。
- 协议对象转换及远程服务客户端。

顶层 `internal` 不导入 Cobra，也不创建命令或直接解释 CLI flags。新增命令时应先确认是否已有可复用能力；新增执行逻辑时应先进入对应能力包，再由 CLI 适配器调用。

## 二进制边界

`st` 与 `sparq-tool` 共用命令树。官网签发的插件安装命令使用 `st`，使用长命令名时参数保持一致。

## 验证

目录调整后至少执行：

```bash
go test ./...
go test -race ./internal/watch ./internal/dev
GOOS=windows GOARCH=amd64 go test -exec /usr/bin/true ./...
```

同时使用以下检查保证 Cobra 不反向进入能力层：

```bash
rg 'github.com/spf13/cobra' internal
```

预期无匹配。

插件安装、启用、更新和恢复由宿主管理。`plugin install` 调用 `internal/remote/host` 向指定宿主提交官网签发的一次性安装令牌，等待宿主返回安装结果。工具链不在本地执行安装流程，也不保存安装令牌。
