# Telegram Translation Bot

用 Go 编写的 Telegram 文本翻译机器人，支持 OpenAI、兼容接口和 OpenRouter。内置中文与英语、日语、俄语之间的双向翻译预设，也可以作为通用助手使用。建议在私聊中使用，权限、限流和会话状态均按聊天 ID 管理。

## 升级前请检查

- `.env.dev` 已停止纳入版本控制。使用开发模式时，请在更新前备份本机的 `.env.dev`，更新后按需恢复。
- 旧版只填了一组 API 密钥时可以沿用原配置。若两组密钥都已填写，**必须设置 `AI_PROVIDER=openai` 或 `AI_PROVIDER=openrouter`**。请确认地址、密钥和模型都在选中供应商的变量组中。
- 旧版 `/adduser` 可能显示授权多天，实际只写入 1 天。**升级不会自动更改已有用户的到期时间**。请用 `/checkuser <用户ID>` 对照原授权记录核实到期时间，再用 `/extend <用户ID> <补足天数>` 补差额。已过期用户从续期时刻重新计算。
- **升级不会追溯删除旧日志里的聊天正文或配置值**。请单独检查已有日志文件、容器日志和备份。

## 配置

将 [`.env.example`](.env.example) 复制为 `.env`，填写以下配置。不要提交本地配置文件。

| 用途 | 环境变量 |
| --- | --- |
| Telegram | `TELEGRAM_BOT_TOKEN` 和 `ADMIN_USER_IDS`，多个管理员 ID 用英文逗号分隔 |
| PostgreSQL | `DB_HOST`、`DB_PORT`、`DB_NAME`、`DB_USER`、`DB_PASSWORD`、`DB_SSLMODE` |
| Redis | `REDIS_HOST`、`REDIS_PORT` |

使用内置数据库时可保留模板中的主机和端口，须设置非空数据库密码。启动时程序通过 GORM AutoMigrate 创建或更新白名单表，并初始化管理员。

### 选择模型供应商

| `AI_PROVIDER` | 必填密钥 | 地址变量及默认值 | 模型变量及默认值 |
| --- | --- | --- | --- |
| `openai` | `OPENAI_API_KEY` | `OPENAI_API_URL` · `https://api.openai.com` | `OPENAI_MODEL` · `gpt-4o` |
| `openrouter` | `OPENROUTER_API_KEY` | `OPENROUTER_API_URL` · `https://openrouter.ai/api` | `OPENROUTER_MODEL` · `openai/gpt-4o` |

`AI_PROVIDER` 留空时，程序按唯一非空的密钥选择供应商。两组密钥均为空、选择不明确或所选组缺少密钥时，程序会在启动时报告配置错误并退出。OpenRouter 可额外设置 `OPENROUTER_HTTP_REFERER` 和 `OPENROUTER_X_TITLE`。

使用 OpenAI 兼容服务时，选择 `openai`，在 `OPENAI_API_URL` 填写 HTTP(S) 基础地址，可带 `/v1`。地址中不要包含用户名、密码、查询参数或片段。

## 部署

### Docker Compose

在项目根目录配置好 `.env` 后运行以下命令，同时启动机器人、PostgreSQL 和 Redis。

```bash
docker compose up -d --build
```

### 使用外部 PostgreSQL

将 `.env` 中的 `DB_HOST` 设为容器可访问的数据库地址，填写外部数据库的端口、库名、用户名、密码和 SSL 模式。只启动机器人和 Redis 即可。

```bash
docker compose up -d --build tg-bot tg_go_redis
```

### 手动部署与开发

准备 Go 1.22+、PostgreSQL 14+ 和 Redis。在项目根目录运行 `go run .`。程序默认读取进程环境变量，不会自动加载 `.env`。开发时可自行将 `.env.example` 复制为 `.env.dev`，填写本机可访问的数据库和 Redis 地址及其他配置，再运行 `go run . -dev`。该模式会用文件中的值覆盖同名环境变量。

编辑 [`config/presets.toml`](config/presets.toml) 可调整按钮、命令和系统提示词。程序不支持热加载。修改预设后，手动部署需重启进程，Docker 部署需按对应方式重新构建并启动服务。

## 常用命令

| 命令 | 用途 |
| --- | --- |
| `/start`、`/help`、`/about` | 打开预设菜单、查看帮助或项目介绍 |
| `/chinese_to_japanese` 等预设命令 | 切换翻译方向并清空旧对话 |
| `/clear` | 清空当前聊天的历史和预设 |
| `/expiry`、`/id` | 查看有效期或当前聊天 ID |
| `/adduser <用户ID> [天数]` | 管理员添加用户，省略天数时默认为 1 天，每天按 24 小时计算 |
| `/extend <用户ID> <天数>` | 管理员续期，未过期时从原到期时间追加，已过期时从当前时间追加 |
| `/checkuser [用户ID]` | 管理员查询所有用户或指定用户的到期情况 |
| `/deleteuser <用户ID>` | 管理员移除普通用户 |

## 运行行为

- **每个机器人令牌运行一个长轮询实例**。同一聊天按接收顺序处理，不同聊天最多并发处理 10 个更新。`/clear` 和切换预设会取消旧会话的翻译请求，避免旧回复重新写回。排序与取消只在单实例内生效。
- **超长回复按 Telegram 长度限制分段**，优先在换行处拆分并按顺序发送。发送失败后停止后续分段。
- **重启机器人不会清空 Redis**，尚未过期的记录继续有效。对话历史在成功写入后保留 30 分钟，预设自选择起保留 24 小时。默认每个聊天每分钟限流 10 条消息，达到上限后仍可使用 `/clear`。
- **运行日志不记录聊天正文、模型回复或密钥**。日志写入标准输出和 `logs/combined.log`，文件按 10 MiB 轮转，最多保留 5 个压缩归档，归档保留期最长 7 天。容器标准输出的留存由部署环境管理。

## 本地验证

```bash
go test ./...
go test -race ./...
go vet ./...
```

竞态检测需要支持 `-race` 的平台和已启用的 CGO 工具链。
