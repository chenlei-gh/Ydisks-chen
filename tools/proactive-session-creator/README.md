# 本机浏览器破冰小服务（`tools/proactive-session-creator`，可选独立方案）

> 说明：主服务现已默认内置 Playwright `BrowserSessionCreator`（直接复用主系统数据库中已登录的闲鱼 Cookie，开关 `PROACTIVE_BROWSER_CREATOR_ENABLED` 默认开启）。仅当你希望隔离运行独立浏览器用户数据目录并显式配置 `PROACTIVE_SESSION_CREATOR_URL` 时，才需要部署本小服务。

用于配合主系统的主动开聊闭环：监听本机回环地址 `127.0.0.1:59191`，复用本机已登录闲鱼的持久化 Chromium 用户数据目录打开商品页并点击「聊一聊」，返回去除 `@goofish` 后缀的 `chat_id`。

所有配置和密钥均通过环境变量注入，不写入仓库。

## 环境变量

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `LISTEN_ADDR` | `127.0.0.1:59191` | 仅允许回环地址 `127.0.0.1`、`localhost`、`::1` |
| `PROACTIVE_SESSION_CREATOR_API_KEY` | 空（强烈建议设置） | `POST /create-session` 的 `Authorization: Bearer <key>` 校验密钥 |
| `BROWSER_PROFILE_DIR` | 空 | 本机已登录闲鱼的持久化浏览器用户数据目录（必须是已存在目录） |
| `HEADLESS` | `true` | 是否以无头模式启动 Chromium（排查或人工登录时可设 `false`） |
| `ACTION_TIMEOUT_SECONDS` | `25` | 单次打开商品页并点击聊一聊的超时秒数（范围 `5-60`） |
| `PLAYWRIGHT_DRIVER_DIR` | 空 | 可选：本地 Playwright Go driver 根目录 |
| `CHROMIUM_EXECUTABLE_PATH` | 空 | 可选：本地 Chromium 可执行文件路径 |

## 启动示例

```bash
export LISTEN_ADDR="127.0.0.1:59191"
export PROACTIVE_SESSION_CREATOR_API_KEY="<自行生成的随机密钥>"
export BROWSER_PROFILE_DIR="/path/to/logged-in-goofish-profile"
go run ./tools/proactive-session-creator
```

主系统启用方式（环境变量）：

```bash
export PROACTIVE_SESSION_CREATOR_URL="http://127.0.0.1:59191"
export PROACTIVE_SESSION_CREATOR_API_KEY="<与小服务相同的密钥>"
```

## 接口约定

- `GET /health`：返回 `{"status":"ok","profile_configured":true,"auth_enabled":true}`，不暴露路径或密钥。
- `POST /create-session`：
  - 请求头：`Content-Type: application/json`，启用密钥时需携带 `Authorization: Bearer <API_KEY>`。
  - 请求体：`{"account_id":"...","item_id":"...","seller_id":"..."}`。
  - 成功：`200 {"chat_id":"<无 @goofish 后缀>"}`。
  - 失败：`{"error_code":"auth_required|risk_required|unavailable","message":"..."}`。
    - 检测到登录弹窗或登录页跳转时立即返回 `401 auth_required`，不自动重试。
    - 检测到滑块或安全验证时立即返回 `403 risk_required`，不自动重试。
    - 服务自身 Bearer 鉴权失败返回 `401 unavailable`，避免主系统误判为闲鱼账号风控熔断。

## 安全与并发约束

- 服务强制仅绑定回环地址，防止暴露已登录浏览器控制口。
- 所有 `POST /create-session` 请求通过全局互斥锁串行执行，避免并发访问同一持久化浏览器目录。
- 严禁把 Cookie、Token、API Key 或真实账号浏览器目录提交到仓库。
