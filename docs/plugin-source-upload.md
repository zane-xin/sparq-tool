# 插件发布审核源码包

插件发布审核源码包用于 `sparq-tool plugin publish` 向平台提交源码。平台收到包后校验归档与清单，并创建 72 小时的上传会话；只有候选产物全部上传并通过 finalize 后，版本才进入人工审核。正式 Artifact 的重新构建和签名由独立可信构建器负责。源码包不是本地安装包，也不直接交给 `install/update` 使用。

## 与发布包的区别

两类包的用途不同：

```text
源码上传包：开发者 -> 平台，用于审核，并作为后续远程构建的输入。
发布包：构建结果 -> 宿主，用于本地安装和更新。
```

源码上传包包含源代码和构建输入；发布包包含运行产物和校验信息。

## 命令边界

```bash
sparq-tool plugin publish [path]
```

先通过 `sparq-tool auth login` 登录 Sparq Cloud。登录态保存在用户级认证 Profile 中。`[path]` 默认为当前目录，必须包含有效的 `plugin.json`。纯前端插件无需 Go 模块。

1. 检查 Profile，保存目标版本和本地恢复状态。平台预检通过且版本有变化时，更新 `plugin.json` 的 `version`。
2. 清理旧的构建清单，按需更新 Go 注册绑定。未命中候选缓存时执行完整构建，生成并校验 `release/manifest.json`。
3. 准备候选包。纯前端生成一个 `frontend_bundle`，Remote Runner 与前端一同交付时为六个平台生成 `managed_remote`。当前纯 Go Remote 插件会因缺少前端产物而无法发布。没有前端和 Remote Runner 时生成一个 `plugin_package`。
4. 生成临时 `tar.gz` 审核源码包并计算 SHA-256。
5. 上传源码包并取得 `source_upload_id` 和平台记录的源码 SHA-256。
6. 逐个上传第 3 步的候选包，绑定同一源码上传记录和源码摘要。
7. 调用 finalize 核对并冻结源码与候选清单，使版本从 `validating` 进入 `review_pending`。
8. 返回源码上传记录、候选 Artifact 数量，以及每个候选包的 ID、目标平台、摘要、校验状态和信任决策。

上传完成后，CLI 会核对平台登记的源码版本、源码 SHA-256，以及每个候选包的来源记录、版本记录、SHA-256、格式、类型、Runtime 和目标平台。任一字段与本地构建结果不一致时，命令不会报告发布成功。

在交互终端中不传版本参数时，命令显示当前版本，并提供保持版本、递增 Patch/Minor/Major 和自定义版本五种选择；直接回车默认递增 Patch。脚本和 CI 必须显式使用以下一种版本策略：

```bash
sparq-tool plugin publish . --bump patch -m "新增文章审核"
sparq-tool plugin publish . --version 2.0.0-beta.1 -m "重构插件运行时"
sparq-tool plugin publish . --version 1.2.3
```

`--bump` 和 `--version` 互斥。`--version` 接受完整 SemVer；需要沿用当前版本时显式传入 `plugin.json` 中的当前版本。`plugin.json` 仍是版本号、应用代码和 Sparq 兼容约束的唯一事实来源，命令行参数会在构建前真实更新该文件。版本写入后，即使构建、打包或上传失败也不会自动回滚，也不会自动创建 Git commit 或 tag。首个版本可以省略版本说明，平台保存为“首次发布”；应用已有其他版本时使用 `-m/--message` 提供版本说明。

发布命令固定使用认证配置中的当前 profile。源码上传幂等键由本地发布会话自动生成和维护；候选构建包使用自身 SHA-256 作为独立幂等键，因此两类文件可以分别重试。这些状态不作为公开命令行参数，避免调用方破坏恢复关系。

命令在改写版本号之前保存目标版本和 attempt key，后续按进度将源码摘要和 `source_upload_id` 等恢复信息写入 `$SPARQ_HOME/sparq-tool/publish-state/`。目录权限为 `0700`，状态文件为 `0600`，不保存 Token 或包内容。中断后再次执行同一目录、endpoint 和 profile 的发布命令，会恢复目标版本、查询服务器已有候选并只补传缺失项，不会重复 bump。finalize 成功后状态文件自动删除。

源码包上传成功但候选构建包或 finalize 失败时，命令不会伪装为完整成功，源码记录仍保持 `uploading`。错误会输出 `source_upload_id` 和 `source_sha256`；修复可重试问题后执行相同命令即可继续。

同一版本已经进入校验或审核流程后，平台不会用不同幂等键提交的新源码静默替换审核快照。CLI 会显示插件 code、版本号，并提示提升 `plugin.json` 版本号；版本被审核驳回后，可以修复源码并重新提交原版本。

## 源码包命名

默认文件名：

```text
<plugin-code>-<version>-source.tar.gz
```

示例：

```text
cms-0.1.0-source.tar.gz
```

`plugin-code` 和 `version` 仍然来自 `plugin.json`，不从目录名推导。

## 源码包根目录

源码包解开后保留一层以插件编码命名的顶级目录。以下是带前端和生成绑定的 Go 插件示例。

```text
<plugin-code>/
├── plugin.json
├── go.mod
├── go.sum
├── bootstrap.go
├── bootstrap/
│   ├── register.go
│   └── registry_gen.go
├── manifest/
│   └── manifest.go
├── release/
│   └── calls.json
├── internal/
├── cmd/
├── frontend/
│   ├── manifest.json
│   ├── package.json
│   ├── pnpm-lock.yaml
│   ├── vite.config.ts
│   └── src/
└── README.md
```

源码上传包保留顶级目录，是为了平台解压多个源码包时不会互相覆盖。发布包将 `release.json` 和 `manifest.json` 放在归档根目录，供宿主安装时读取。

## 构建所需的文件

- 所有插件都需要根目录的 `plugin.json`。
- Go 插件保留 `go.mod`、根包 `bootstrap.go`、`manifest/` 和构建所需的源码与资源。使用生成绑定时，工具还会核对 `bootstrap/registry_gen.go` 和 Provider 所在包的 `registry_gen.go`。
- 带前端的插件保留 `frontend/manifest.json`、`frontend/package.json` 及前端源码，包括入口 `frontend/src/frontend.ts`。
- 发布 Go 插件时工具单独写入 `release/calls.json` 供审核。该文件不参与运行时授权。

## 可以包含

- `README.md`
- `docs/`
- 示例配置
- 测试文件
- 前端锁文件，例如 `pnpm-lock.yaml`
- 可选的 `.sparqignore`

## 不应包含

- `bin/`
- 本地 `release/` 目录中的旧产物
- `frontend/dist/`
- `frontend/node_modules/`
- `.git/`
- `.env` 和非示例环境文件
- `*.log`、`*.sqlite`、`*.sqlite-shm`、`*.sqlite-wal`
- `checksums.txt`
- `release.json`
- `signatures/`

## 使用 `.sparqignore`

插件根目录可以创建 `.sparqignore`，额外排除不属于审核构建输入的本地文件。规则逐行处理，支持空行、`#` 注释、`!` 反选、以 `/` 锚定插件根目录、以 `/` 结尾匹配目录，以及 `*`、`?`、`**` 通配符：

```text
.idea/
coverage/
tmp/**
docs/**
!docs/publish-notes.md
```

后出现的规则覆盖先前规则。`.sparqignore` 必须是插件根目录中的普通文件。工具始终保留以下已存在的文件。

- `plugin.json`、`go.mod`、`go.sum`、`sparq.build.yaml` 和 `.sparqignore`。
- `bootstrap.go`、`bootstrap/registry_gen.go` 和 `app/` 下各包的 `registry_gen.go`。
- `frontend/manifest.json`、`frontend/package.json` 和 `frontend/src/frontend.ts`。

不要排除业务声明和其他构建依赖。`!` 不能重新包含环境凭据、私钥或工具已排除的本地目录。

## 平台构建职责

当前平台收到源码上传包后负责：

- 校验 ZIP、TAR 或 TAR.GZ 归档边界和大小。
- 从 `plugin.json` 解析应用代码、版本号和 Sparq 兼容约束。
- 校验当前登录用户是应用所属开发者的启用成员。
- 在同一事务内创建版本、登记源码并进入 `validating/uploading`。
- finalize 时原子冻结候选清单，完成后才进入 `review_pending`。

源码上传包不承诺可直接运行。package v1 先保存到 `marketplace_candidate_artifacts`。平台开发者主体上传的 `frontend_bundle` 或完整六平台 `managed_remote` 通过结构校验后进入 `internal_review`；人工审核同时核对源码摘要，审核通过后将候选包提升为 `trusted` 并登记到 `marketplace_artifacts`。普通开发者主体上传的候选包仍为 `rebuild_required`，由后续平台构建服务基于同一源码摘要重新构建。`plugin_package` 兼容候选包不会直接提升。
