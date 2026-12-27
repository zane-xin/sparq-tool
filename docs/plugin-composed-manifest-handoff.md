# 从插件声明构建完整清单

所有插件都在根目录用 `plugin.json` 声明包信息。管理端、Local 宿主和 Remote Runner 使用的完整清单还包含运行方式、能力、入口和构建产物。发布前在插件根目录执行以下命令，构建前需装好项目依赖。

```sh
st manifest validate plugin.json
st plugin build --target all
st plugin package
```

构建成功后，`release/manifest.json` 保存完整协议清单，`release/build.json` 保存本机打包时核对的摘要。打包命令把基础声明 `plugin.json` 和完整清单 `manifest.json` 一起放进[发布包](plugin-package-format.md)。

## 填写 plugin.json

以下示例展示 CMS 插件的包信息。

```json
{
  "code": "cms",
  "name": "内容管理",
  "version": "0.1.0",
  "description": "管理栏目与文档",
  "authors": [
    { "name": "CMS 维护组", "email": "cms@example.org" }
  ],
  "docs_url": "https://example.org/cms",
  "protocol": { "range": ">=0.1.0 <0.2.0" }
}
```

`code`、`name`、`version` 和 `protocol.range` 必填。编码以小写字母开头，后续允许小写字母、数字和连字符。工具用 `code` 同时填写协议清单的 ID 和 Code。发布时 `version` 使用 SemVer。`description`、`authors` 和 `docs_url` 按需填写，作者邮箱可省略。

从旧版 YAML 迁移时，将包信息直接放到 JSON 顶层，文档地址使用 `docs_url`，兼容范围写在 `protocol.range`。删除旧版的 `apiVersion`、`kind`、`id`、`metadata` 和 `sparq` 层级。工具只读取名为 `plugin.json` 的主清单，遇到未声明的字段会报错。

## 组合 Go 和前端声明

- Go 插件的 `manifest/manifest.go` 在 `Compose` 中指定运行方式、共享资源和生命周期阶段，并组合各文件中的业务声明。按需创建 `manifest/caps.go` 声明对外能力、`manifest/directive.go` 声明站点指令、`manifest/event.go` 声明公开事件。根包 `bootstrap.go` 维护 `Manifest()`，Local、Remote 和构建工具都调用这个入口。
- 前端项目在 `frontend/manifest.json` 声明宿主要求、入口及前端能力。构建时工具写入 `frontend/artifact.json`，有独立的本地 iframe 入口时还要提供 `frontend/entry-artifact.json`。这些摘要由构建产生。
- 纯前端插件没有 Go 模块，工具直接将包信息、前端声明和构建产物合入协议清单。

下面是混合插件根包的关键片段，省略了包名、导入和 `Register`。纯 Go 插件只嵌入 `plugin.json`。

```go
//go:embed plugin.json frontend/*.json
var declarations embed.FS

func Manifest() plugin.Manifest {
    return plugin.MustCompose(declarations, bootstrap.ComposeManifest)
}
```

`frontend/*.json` 允许尚未生成前端产物时直接编译，也会把该目录第一层的其他 JSON 文件嵌入二进制。该目录不要放私有配置。`plugin.MustCompose` 仅读取包信息、前端声明和对应的产物信息。使用生成绑定时，`bootstrap.ComposeManifest` 调用业务包的 `manifest.Compose`，并合入从处理器签名推导的契约。手工装配的插件可直接传入 `manifest.Compose`。

迁移已有 Go 插件时，先把根包入口改为上述形式，移除旧的根包清单生成文件，避免重复定义 `Manifest()`。使用支持 `plugin.MustCompose` 的 `sparq-protocol`，再执行[绑定生成命令](commands.md#manifest-validate-与-manifest-generate)和完整构建。修改包信息后重新编译，已编译的 Runner 仍保留旧的嵌入内容。

## 构建和打包失败时检查什么

完整构建先处理前端，再更新 Go 绑定、运行 Go 测试并按需编译 Runner。工具在临时目录中生成导出程序，通过 `go run` 调用可信插件的 `Manifest()`，校验结果后写入 `release/manifest.json`。

| 现象 | 检查项 |
| --- | --- |
| Go 导出程序无法执行 | 根包应可导入并公开 `Manifest()`，标准输出只写 JSON，诊断日志写到标准错误。 |
| 导出的前端声明与文件不一致 | 核对嵌入范围和本次前端产物。Go 组合代码应保留前端声明和文件摘要。 |
| 缺少构建清单或摘要失效 | 重新执行 `st plugin build --target all`。混合插件单独构建一个阶段后也要完整构建。 |

`st plugin package` 不执行插件代码。即使用 `--manifest-json` 指定其他路径，清单也必须与本次构建摘要一致。
