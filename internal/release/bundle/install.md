# Sparq 安装包

该目录是可以直接部署的 Sparq 默认应用，不包含数据库、日志、上传文件、已安装插件或主题。

首次运行前不需要手动创建 `run/` 或 `storage/`，Web 安装流程会完成基础目录和配置初始化。默认配置位于 `config/app.yaml`，完整配置参考位于 `config/app.example.yaml`。

在 macOS 或 Linux 上执行以下命令。

```bash
./sparq run
```

在 Windows 上执行以下命令。

```powershell
.\sparq.exe run
```

启动后，在安装地址后加上 `?token=安装令牌`，将占位文字替换成终端显示的令牌，再用浏览器打开。安装完成后，运行数据会保存在 `sparq` 可执行文件所在目录的 `storage/`，插件和主题分别保存在同级的 `plugins/` 与 `themes/`。从其他工作目录启动也会使用该目录。升级或重新解压安装包时不要覆盖这些用户资产。

`manifest.json` 描述安装包版本、目标平台和文件摘要，`checksums.txt` 可用于校验包内文件是否完整。

## 修改实例配置

首次安装后，在应用根目录的 `.env` 中修改站点和数据库设置，重启后生效。系统环境变量优先于文件，对应的外部密码不会写回。保管好 APP_KEY 和数据库凭据，仅允许应用用户读取该文件。升级时请一并保留安装标记 `storage/installed` 和实例身份文件 `storage/sparq.json`。

默认连接名为 install，表前缀使用 DB_PREFIX。SQLite 的 DB_DATABASE 是相对应用根目录的文件路径。MySQL 和 PostgreSQL 使用库名，并填写 DB_HOST、DB_PORT、DB_USERNAME 和 DB_PASSWORD。使用高级连接串 DB_DSN 时请移除结构化连接参数。已有数据库可直接连接，仅在明确需要且具备建库权限时勾选创建。切换连接或前缀会改变应用实际访问的表，不会搬迁数据。
