# Ydisks闲鱼助手（中文）

基于 Go 与 React 19 构建的自托管闲鱼多账号管理、消息回复、AI 销售与采购助手、自动发货、转卖经营及断线恢复系统

[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=black)](frontend/package.json)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-17-4169E1?logo=postgresql&logoColor=white)](compose.yml)
[![正式发布](https://github.com/chenlei-gh/Ydisks-chen/actions/workflows/release.yml/badge.svg)](https://github.com/chenlei-gh/Ydisks-chen/actions/workflows/release.yml)

[English README](README.md) · 中文文档 · [中文 Wiki](docs/wiki/Home.zh-CN.md) · [English Wiki](docs/wiki/Home.md)

[功能特性](#功能特性) · [系统架构](#系统架构) · [快速开始](#快速开始) · [配置说明](#配置说明) ·
[Docker 部署](#docker-部署) · [开发指南](#开发指南) · [贡献指南](CONTRIBUTING.md) ·
[安全策略](SECURITY.md) · [行为准则](CODE_OF_CONDUCT.md) · [开源协议](#开源协议)

操作手册见 [在线使用手册](https://xianyu.ydisks.com/manual/)（源文件为仓库内的 [Wiki 文档](docs/wiki/Home.zh-CN.md)）：包含数据库选择、账号接入、在线聊天、主动开聊、账号自动任务、批量铺货、自动化发货、AI、通知和运维流程。

> [!IMPORTANT]
> 本项目仅用于个人技术学习研究，**未获得闲鱼/阿里巴巴任何官方授权**。
>
> 本项目调用闲鱼网页端非公开接口，使用本软件将违反闲鱼用户协议，可能造成闲鱼账号封禁。
>
> 本项目是社区维护的非官方工具，与闲鱼、阿里巴巴集团及其关联公司无隶属、合作或授权关系。
>
> 请仅在遵守当地法律法规的前提下使用，所有使用该代码造成的一切后果，全部由使用者自行承担，项目作者不承担任何责任。
>
> 收到平台下架通知时，本项目会随时删除归档。
>
> **有账号登录时，不要频繁重启本程序！每次重启都会向闲鱼申请登录凭证，达到频率阈值可能触发风控。**

## 项目简介

Ydisks闲鱼助手是一个面向闲鱼卖家与小型转卖团队的自托管管理后台。它将多账号运行时、即时消息、主动联系卖家、
卖家与买家侧 AI 助手、订单、商品、卡密库存、发货模板、自动化规则、二手转卖经营、断线恢复与人工核对、
实时运行日志及多渠道告警整合在同一个 Web 管理台中。

Go 服务端负责扫码登录、Cookie 续期、账号级低频节流的 MTOP 请求和 WebSocket 消息链路；Chromium
（Playwright）负责浏览器指纹读取、token 滑块验证以及主服务内置的主动开聊破冰流程。

### 适用场景

- 多个闲鱼账号的统一在线状态、聊天消息与断线恢复核对管理
- 数字商品、兑换码、链接、图片或 API 回调内容的自动交付（可选配合 `cmd/netdisk-mcp-bridge` 对接网盘直链/提取码）
- 付款后自动发货、分阶段砍价免拼、评价赠品、超时求评价与拍下未付款自动改价
- 主动联系闲鱼卖家（含分级风控熔断与买家角色隔离）以及独立的买家侧 AI 采购助手
- 可控的卖家 AI 客服（常规模式与 `smart_sales` 智能销售策略，支持历史报价延续、承诺拦截与手机端手动接管）
- 商品/订单同步、列表 `isSKU` 单/多规格识别与发布、CSV/XLSX/TSV 与可选 ZIP 批量铺货，以及二手转卖经营与复盘

## 功能特性

| 模块 | 能力 |
| --- | --- |
| 账号管理 | 多账号启停、扫码登录、资料刷新、在线状态、登录审计、备注管理及独立“自动免拼”开关 |
| 凭证续期 | Cookie/token 定时续期、WebSocket 凭证更新、冷却与失败停用、风控熔断保护 |
| 即时消息 | 按账号隔离的在线聊天、会话与历史消息、闲鱼表情、文本/图片收发、官方系统消息识别、关键词回复（多表达式、包含/正则、多商品范围）、默认回复及仅回复一次 |
| 主动开聊（买家侧） | 支持在聊天页“主动开聊”弹窗或通过 `POST /api/v1/chat/proactive` 发起；默认内置主服务 Playwright 浏览器破冰（复用数据库内已登录账号 Cookie 与隔离上下文，也可切换为可选的回环 HTTP 服务 `tools/proactive-session-creator`）。支持精确匹配「聊一聊」与下单页快速失败、`detail_busy` 时浏览器回退提取 `seller_id`、WebSocket 帧解析提取 `chat_id`、`@goofish` 后缀归一化、禁止联系自己商品、持久化 `account_role=buyer` 与人工接管模式、短暂 RGV587 与 24 小时 `blocked_risk` 分级熔断（返回剩余冷却秒数）及管理员接口 `POST /api/v1/admin/chat/proactive/blocks/{account_id}/reset` 手动解除熔断 |
| 卖家 AI 与 `smart_sales` | OpenAI 兼容 API、模型发现、完整连接链路测试、“仅砍价” / “全场景客服” / `smart_sales` 智能销售策略；扩展改价追问意图、跨轮继承 `last_our_offer` 已报价格、统一一口价与关闭自动改价行为、`promise_guard` 报价下限与否定短语拦截，以及卖家手机 App 手动回复上下文纳入（自动人工接管由 `SELLER_MOBILE_TAKEOVER_ENABLED` 控制，默认关闭） |
| 买家 AI 采购助手 | 独立的买家侧 AI 采购助手，与卖家自动回复规则严格隔离，尊重 `account_role=buyer` 与手机端人工接管 |
| 自动化中心 | 拍下未付款自动改价、付款后自动发货、分阶段砍价免拼、评价后赠品、超时未评价提醒、失败任务检查点恢复、`needs_review` 人工处理通知与幂等保护 |
| 断线重连与休眠唤醒恢复 | WebSocket 心跳墙钟时间跳跃检测（防止休眠后僵尸连接）、异步恢复协调器、未读消息补偿扫描、单页订单增量对账、回复幂等账本及三方言持久化进度（`00084_recovery_state.sql`） |
| 运行日志与恢复核对 UI | 实时运行日志流（按等级/来源/关键字过滤、暂停/清屏/自动滚动），并在「运行日志」内提供「恢复与核对」页签（对接 `/api/v1/recovery/**`），展示汇总指标、账号对账进度、手动触发扫描及非终态账本人工核对（标记已发 / 跳过 / 允许重试） |
| 账号自动任务 | 基于本地记录的买家确认收货事件执行自动评价、按北京时间每日擦亮、手动执行、执行记录与幂等保护 |
| 卡密库存与发货模板 | 文本、批量卡密、图片和 API 四种交付类型（可选搭配 `cmd/netdisk-mcp-bridge`）；多条顺序消息及订单/买家/卡密/自定义变量模板 |
| 商品管理 | 商品同步、手工关联、依据列表 `isSKU` 判断单/多规格（缺失或 `false` 按非多规格处理）、发布与图片排序、类目查找、CSV/XLSX/TSV 与可选 ZIP 批量铺货 |
| 订单管理 | 订单同步、编辑、平台发货、补发卡密、确认发货与异常状态处理 |
| 二手转卖经营（`resale`） | 行情监测与去噪校准、多模态验货、面单 OCR、候选选品、草稿发布、自动成交对账、滞销调价参谋与托管降价、每日经营简报、AI 分层路由与预算熔断、老商品接入及开卖就绪自检（`readiness`） |
| 资源库与知识库 | 复用图片素材与知识库内容（`library`），服务于商品发布、模板与 AI 回复 |
| 数据看板 | 活跃账号、订单、营收、库存、商品销量与金额统计 |
| 通知告警 | Bark、钉钉、飞书、企业微信、Telegram、邮件与自定义 Webhook，支持独立 `needs_review` 人工处理告警分类 |
| 存储、契约与安全 | SQLite/MySQL/PostgreSQL、嵌入式 Goose 迁移、`api/openapi.yaml` 作为 `/api/v1/**` 唯一契约源并生成只读 TS 类型、敏感字段 AES-256-GCM 加密、日志脱敏与出站地址校验 |

## 系统架构

```mermaid
flowchart LR
    UI["React 19 管理后台 (app -> features -> shared)"] --> API["Go / chi /api/v1 + OpenAPI"]
    API --> App["internal/application (用例编排与事务)"]
    App --> Store["internal/db (SQLite / MySQL / PostgreSQL)"]
    App --> Adapter["internal/adapter (接线与协调器)"]
    Adapter --> Manager["internal/account (多账号监督)"]
    Manager --> Engine["internal/engine (运行时、AI、回复账本)"]
    Engine --> WS["internal/xianyu/ws (心跳休眠检测与帧解析)"]
    Engine --> MTOP["internal/xianyu/mtop (低频节流客户端)"]
    Adapter --> Recovery["Recovery Coordinator (补拉与对账)"]
    Adapter --> Automation["internal/automation (交付与调度)"]
    Automation --> Notify["internal/notify (通知渠道)"]
    Adapter -. "浏览器 / 内置破冰" .-> Chromium["internal/browser (Playwright / Chromium)"]
    Adapter -. "可选外部 HTTP 破冰" .-> Creator["tools/proactive-session-creator"]
```

核心目录职责：

- `api/openapi.yaml`：`/api/v1/**` 与 `/health` 的唯一契约源（生成 `frontend/shared/api-contract/generated/schema.ts`）
- `cmd/`：`server`、`browser-install`、`tray`、`init-admin`、`dbverify`、`dbseed`、`netdisk-mcp-bridge`、`spike`
- `internal/composition`：唯一生产组合根，装配应用服务与运行时依赖
- `internal/application`：用例编排、所有权校验、事务边界与补偿（含 `chat`、`orders`、`recovery` 与转卖业务）
- `internal/adapter`：引擎、自动化、恢复协调器与主动开聊 `SessionCreator` 接线层
- `internal/xianyu`：登录协议、Cookie、低频节流 MTOP（`mtop/pacer.go`）、WebSocket 客户端与休眠时间跳跃检测（`ws/suspend.go`）
- `internal/engine`：单账号生命周期、消息处理、`smart_sales` 与 `promise_guard`、买卖角色隔离、外发协调与回复幂等账本
- `internal/automation`：自动发货、分阶段免拼、评价赠品、求评价、调度器与检查点恢复
- `internal/browser`：Playwright/Chromium 自动化、浏览器指纹、主动开聊破冰（`proactive_session.go`）及生产冻结的滑块验证能力
- `internal/db`：多方言仓储、静态加密、恢复状态与管理查询、嵌入式 Goose 迁移
- `internal/server`：chi HTTP/SPA transport、管理端鉴权、`/api/v1/**` 处理器与内嵌前端静态产物（`internal/webui/static/`）
- 其他支撑包：`internal/chat`、`internal/reconciliation`、`internal/orderspec`、`internal/money`、`internal/deliverytemplate`、`internal/keywordmatch`、`internal/logging`、`internal/logsafe`、`internal/netguard`、`internal/auth`、`internal/httpapi`、`internal/uploadroot`、`internal/version`
- `frontend/app/features/`：`accounts`、`cards`、`chat`、`dashboard`、`delivery-templates`、`items`、`library`、`logs`（含「恢复与核对」页签）、`notifications`、`orders`、`readiness`、`resale`、`rules`、`sales`、`session`、`settings`、`system`
- `tools/`：`architecturecheck`、`apicheck`、`commentlint`、`docscheck`、`migrationcheck`、`smoke`、`release`、`iconconv` 及可选的 `proactive-session-creator`

## 核心业务与防风控约束

详见 `AGENTS.md` 与 `docs/` 目录下的权威规范：

- **MTOP 低频节流（不可放宽）**：所有 MTOP 出站请求必须经过 `internal/xianyu/mtop/pacer.go`（同账号请求起点间隔 ≥2 秒加随机抖动，后台批量任务 ≥5 秒）；遇到 `RGV587` 风控、会话过期或 Token 耗尽立即中止本批次。
- **砍价免拼与自动发货严格顺序**：全部由 WebSocket 系统消息驱动。“待刀成”阶段仅按“自动免拼”开关调用免拼，严禁发卡或确认发货；“已成功小刀，待发货”阶段才执行发卡/模板；发卡成功后才允许按开关执行普通确认发货。兜底任务不得调用免拼或抢跑阶段。
- **商品列表空 `cardList` 语义**：成功响应省略 `cardList` 字段代表当前无在售商品，按空列表正常完成同步，不视作异常。
- **滑块验证生产冻结**：`docs/slider-captcha-frozen-spec.md` 列出的滑块实现与测试均已冻结，未经明确授权不得修改。
- **敏感数据边界**：日志、恢复核对界面、通知、API 报错和测试输出均不得包含明文 Cookie、Token、密码或私有消息正文。

## 页面预览

![Ydisks闲鱼助手预览](https://raw.githubusercontent.com/chenlei-gh/Ydisks-chen/main/docs/img/preview_account.png)

![Ydisks闲鱼助手预览](https://raw.githubusercontent.com/chenlei-gh/Ydisks-chen/main/docs/img/preview_im.png)

![Ydisks闲鱼助手预览](https://raw.githubusercontent.com/chenlei-gh/Ydisks-chen/main/docs/img/preview_auto.png)

## 快速开始

### 方式一：Docker Compose（推荐）

支持 Linux x86_64、Linux ARM64 与 Apple Silicon。需要 Docker Engine / Docker Desktop 及 Docker Compose v2。

```bash
git clone https://github.com/chenlei-gh/Ydisks-chen.git
cd Ydisks-chen
cp .env.example .env
```

在 `.env` 中至少配置 `POSTGRES_DB`、`POSTGRES_USER`、`POSTGRES_PASSWORD`、`DATABASE_URL`、`XIANYU_DATA_KEY` 和 `XIANYU_ADMIN_PASSWORD`：

```dotenv
POSTGRES_DB=xianyu
POSTGRES_USER=xianyu
POSTGRES_PASSWORD=replace-with-a-strong-password
DATABASE_URL=postgres://xianyu:url-encoded-password@postgres:5432/xianyu?sslmode=disable
XIANYU_DATA_KEY=replace-with-a-long-lived-random-key
XIANYU_ADMIN_PASSWORD=replace-with-an-admin-password
```

生成随机值示例：

```bash
openssl rand -hex 24
openssl rand -base64 48
```

启动应用与 PostgreSQL：

```bash
docker compose up -d
```

浏览器访问 `http://localhost:59188`，使用 `admin` 和配置的密码登录。升级前请先备份数据库和 `.env`。

### 方式二：从源码运行

环境要求：**Go 1.26.4+**、**Node.js 24+** 与 npm、Chromium 系统依赖（可选 SQLite）。

```bash
git clone https://github.com/chenlei-gh/Ydisks-chen.git
cd Ydisks-chen
npm --prefix frontend ci
npm --prefix frontend run build
go run ./cmd/server -db data/xianyu_data.db -addr 127.0.0.1:59188
```

数据库尚无管理员时，首次访问管理页面会弹出初始化表单。无头或运维环境可通过命令行初始化：

```bash
go run ./cmd/server -init-admin -db data/xianyu_data.db -admin-password 'replace-with-a-strong-password'
```

前端构建产物通过 Go `go:embed` 嵌入二进制，修改前端后需重新执行 `make frontend` 并重启服务。

### 方式三：桌面端安装包

安装包内含 `xianyu-server`（后端及配套 Chromium/Playwright runtime）与 `xianyu-tray`（Windows 托盘或 macOS 菜单栏控制器），无需额外下载浏览器。

| 平台 | 服务 | 控制器 | 数据与日志目录 |
| --- | --- | --- | --- |
| Windows | `YdisksXianyuHelper` Windows Service | `xianyu-tray.exe` | `C:\ProgramData\YdisksXianyuHelper` |
| macOS | `com.ydisks.xianyu-helper.server` LaunchAgent | `Ydisks闲鱼助手.app` 菜单栏程序 | `~/Library/Application Support/YdisksXianyuHelper` 与 `~/Library/Logs/YdisksXianyuHelper` |
| Linux | `ydisks-xianyu-helper.service` systemd 单元 | 无桌面托盘 | `/var/lib/ydisks-xianyu-helper` 与 `/var/log/ydisks-xianyu-helper` |

本机 macOS arm64 打包：

```bash
npm ci --prefix frontend
npm run build --prefix frontend
mkdir -p dist/macos/arm64
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/xianyu-server ./cmd/server
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/browser-install ./cmd/browser-install
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/xianyu-tray ./cmd/tray
packaging/macos/build-pkg.sh 0.0.0-local "$PWD/dist/macos" arm64
```

Intel macOS 请将 `arm64` 替换为 `amd64`。无签名证书时生成未签名 `.pkg`。正式发布流水线会在各原生架构完成编译、测试、Chromium 启动与 `/health` 校验，经 `production-release` 审批后发布全平台安装包、`SHA256SUMS` 与多架构 Docker 镜像。

## 初次使用

1. 访问 `http://127.0.0.1:59188` 登录管理员后台。
2. 在「账号管理」使用闲鱼 App 扫码登录，按官方流程完成必要的安全/人脸验证。
3. 等待账号上线后同步商品与订单。
4. 在「卡密库存」维护交付内容（对接网盘 API 交付时可配合 `cmd/netdisk-mcp-bridge`）。
5. 配置「自动化规则」「发货模板」「回复规则」和「AI 设置」（按需启用 `smart_sales` 或买家采购助手策略）。
6. 在「在线聊天」查看消息历史、收发测试或发起主动联系卖家。
7. 在「运行日志 → 恢复与核对」查看 WebSocket 健康、消息/订单对账进度、手动触发扫描并核对 `needs_review` / `uncertain` / `failed` 账本记录。
8. 按需配置通知渠道（含人工处理告警）与账号自动任务。

Go 客户端目前仅支持扫码登录。请勿泄露 Cookie、密码、二维码或验证链接。

## 配置说明

配置优先级：

```text
DATABASE_URL > -db-url > -db
```

### 基础环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `DATABASE_URL` | 空 | SQLite、MySQL 或 PostgreSQL 连接 URL |
| `XIANYU_DATA_KEY` | 空 | 敏感字段加密主密钥；生产环境必须固定并备份 |
| `XIANYU_ADMIN_PASSWORD` | 空 | Docker Compose 非交互初始化管理员密码 |
| `XIANYU_UPLOAD_DIR` | `data/uploads` | 批量铺货上传文件与临时资源目录 |
| `LOG_LEVEL` | `info` | `debug`、`info`、`warn`、`error` |
| `LOG_FORMAT` | `text` | `text` 或 `json` |
| `TZ` | 系统时区；Docker 为 `Asia/Shanghai` | 容器与日志时区 |

### 浏览器与滑块环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `BROWSER_HEADLESS` | 按账号设置；Docker 为 `true` | 强制开启或关闭无头 Chromium |
| `PLAYWRIGHT_DRIVER_PATH` | 自动发现 | Playwright driver 目录 |
| `PLAYWRIGHT_BROWSERS_PATH` | 自动发现；Docker 为 `/ms-playwright` | Chromium runtime 目录 |
| `PLAYWRIGHT_NODEJS_PATH` | 自动发现 | Playwright 使用的 Node.js 可执行文件 |
| `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` | 自动发现 | 仅在需要强制指定外部 Chromium 时使用 |
| `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD` | 源码 `false` / Docker `true` | 跳过浏览器下载 |
| `PLAYWRIGHT_BROWSER_INSTALLER` | 自动发现 | 可选 `browser-install` 辅助程序路径 |
| `CAPTCHA_BROWSER_PROXY` | 空 | token 滑块 Chromium 使用的无凭证 `http(s)`、`socks4`、`socks5` 代理 |
| `CAPTCHA_IGNORE_CERT_ERRORS` | `false` | 仅受控 TLS 检查环境可设为 `true` |

### 主动开聊与断线恢复环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `PROACTIVE_BROWSER_CREATOR_ENABLED` | `true` | 未配置外部 HTTP 地址时，默认启用主服务内置 Playwright 破冰 |
| `PROACTIVE_BROWSER_TIMEOUT_SECONDS` | `40` | 内置浏览器破冰总超时预算（有效范围 `1`–`90` 秒） |
| `PROACTIVE_SESSION_CREATOR_URL` | 空 | 可选外部破冰服务地址（强制仅允许回环地址 `127.0.0.1` / `localhost`） |
| `PROACTIVE_SESSION_CREATOR_API_KEY` | 空 | 调用外部破冰服务时附带的可选 Bearer API Key |
| `SELLER_MOBILE_TAKEOVER_ENABLED` | `false` | 仅显式设为 `1`/`true`/`yes`/`on` 时，卖家手机 App 手动回复会自动将该会话切为人工接管 |
| `RECONNECT_BACKFILL_ENABLED` | `true` | WebSocket 重连/休眠唤醒恢复协调器总开关 |
| `RECONNECT_BACKFILL_MESSAGE_ENABLED` | `true` | 是否开启未读消息补偿扫描 |
| `RECONNECT_BACKFILL_ORDER_ENABLED` | `true` | 是否开启单页订单增量补偿 |
| `RECONNECT_BACKFILL_WINDOW_MINUTES` | `30` | 未读消息补偿回溯窗口（分钟） |
| `RECONNECT_BACKFILL_ORDER_WINDOW_HOURS` | `24` | 订单补偿参考窗口（小时） |
| `RECONNECT_BACKFILL_COOLDOWN_SECONDS` | `120` | 同账号两次恢复扫描之间的最小冷却时间（秒） |
| `RECONNECT_BACKFILL_SETTLE_SECONDS` | `5` | WS 注册上线后等待实时推流落地的静默期（秒） |
| `XIANYU_PENDING_SHIP_CATCHUP` | 开启 | 待发货兜底扫描与检查点续跑止血开关；设为 `0` 时跳过 |
| `XIANYU_CONTINUE_AFTER_UNCERTAIN` | 开启 | 消息动作结果不确定时是否放行后续幂等状态动作；设为 `0` 保持熔断 |

前端构建还支持 `VITE_AMAP_JS_KEY`（覆盖高德 JS API 公开 Key，变更后需重跑 `make frontend`）。

Docker Compose 额外支持：`COMPOSE_PROJECT_NAME`、`POSTGRES_IMAGE`、`POSTGRES_DB`、`POSTGRES_USER`、`POSTGRES_PASSWORD`、`XIANYU_IMAGE`、`XIANYU_BIND_ADDRESS`、`XIANYU_HTTP_PORT`。

### 命令行参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-db` | `data/xianyu_data.db` | SQLite 数据库路径 |
| `-db-url` | 空 | `sqlite://`、`mysql://` 或 `postgres://` 连接 URL |
| `-addr` | `:59188` | HTTP 监听地址 |
| `-web` | 内嵌前端 | 外部前端静态资源目录（需含 `index.html`） |
| `-workdir` | 空 | 服务工作目录 |
| `-playwright-runtime-root` | 空 | 安装包随附的 Playwright runtime 根目录 |
| `-playwright-driver-dir` | 空 | Playwright driver 目录 |
| `-playwright-browser-dir` | 空 | Playwright 浏览器缓存目录 |
| `-data-key-file` | 空 | `XIANYU_DATA_KEY` 持久化文件（不存在时自动生成） |
| `-secure` | `false` | 为管理端 Cookie 添加 `Secure` 属性（HTTPS 部署应启用） |
| `-no-browser` | `false` | 禁用 Chromium（指纹读取、滑块与内置破冰不可用） |
| `-log-level` | 环境变量或系统设置 | 覆盖日志等级 |
| `-log-format` | 环境变量或系统设置 | 覆盖日志格式 |
| `-v` | `false` | 启用 debug 日志 |
| `-init-admin` | `false` | 初始化或重置 `admin` 后退出 |
| `-ensure-admin` | `false` | 仅在 `admin` 不存在时初始化 |
| `-admin-email` | `admin@example.com` | 初始化管理员邮箱 |
| `-admin-password` | 空 | 初始化管理员密码 |
| `-service` | `false` | Windows Service 运行模式 |
| `-version` | `false` | 输出版本与构建信息后退出 |

### 数据库连接示例

```bash
# SQLite
DATABASE_URL="sqlite://data/xianyu_data.db" ./xianyu-server

# MySQL（应用会自动补齐 multiStatements=true 与 clientFoundRows=true）
DATABASE_URL="mysql://user:pass@tcp(127.0.0.1:3306)/xianyu" ./xianyu-server

# PostgreSQL
DATABASE_URL="postgres://user:pass@127.0.0.1:5432/xianyu?sslmode=disable" ./xianyu-server
```

每次启动会自动执行对应数据库方言的嵌入式 Goose 迁移；生产升级前仍建议先做好备份。

## 可选配套工具

- **`cmd/netdisk-mcp-bridge`**：对接 API 卡密发货的 MCP/SSE 桥接工具，支持提取码处理。详见 [`cmd/netdisk-mcp-bridge/README.md`](cmd/netdisk-mcp-bridge/README.md)。
- **`tools/proactive-session-creator`**：独立监听 `127.0.0.1:59191` 的可选本机浏览器破冰服务，适合希望将破冰浏览器目录与主服务隔离的部署。详见 [`tools/proactive-session-creator/README.md`](tools/proactive-session-creator/README.md)。

## Docker 部署

默认镜像配置在 `compose.yml` 中，可通过 `XIANYU_IMAGE` 覆盖并建议在生产环境固定版本或 `sha-*` 标签。

```bash
docker compose up -d
docker compose ps
curl -fsS http://127.0.0.1:59188/health
docker compose logs --tail=200 app
```

升级（请先备份）：

```bash
docker compose pull app
docker compose up -d
docker compose logs --tail=100 app
```

备份 PostgreSQL：

```bash
set -a
. ./.env
set +a
docker compose exec -T postgres pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
  > "xianyu-$(date +%Y%m%d-%H%M%S).sql"
```

`docker compose down` 会保留数据卷，生产环境切勿使用 `down -v`。HTTPS 反向代理请使用 Caddy / Nginx / Traefik，并为应用启用 `-secure`。

## 开发指南

### 本地开发

```bash
go run ./cmd/server -db data/xianyu_data.db -addr :59188
npm --prefix frontend ci
npm --prefix frontend run dev   # http://localhost:3000 代理至 :59188
make frontend                   # 构建至 internal/webui/static/
make build                      # 编译 ./cmd/server
```

### 质量检查与门禁（对齐 `Makefile`）

```bash
make fmt               # 格式化 Go 代码
make architecture      # tools/architecturecheck 架构边界检查
make api-generate      # 从 api/openapi.yaml 生成只读 TS transport 类型
make api-check         # OpenAPI 规范、路由登记与生成产物漂移校验
make docs-check        # tools/docscheck 校验 docs/wiki 与代码事实一致
make migration-check   # tools/migrationcheck 校验三方言迁移对齐
make comments          # Go 与 TS/TSX 中文语义注释检查
make vet               # go vet ./...
make lint              # golangci-lint run ./...
make test              # go test ./...
make test-server-race  # server 生命周期与凭证并发 race 子集
make test-multidb      # 三方言严格回归（需提供 TEST_MYSQL_URL 与 TEST_POSTGRES_URL）
make smoke             # 构建并启动真实二进制，验证健康检查、初始化、登录、首页与优雅退出
make cover             # Go 全量语句覆盖率
make cover-browser     # 本地 Chromium 集成覆盖率（RUN_BROWSER_INTEGRATION=1）
make cover-frontend    # 前端 V8 覆盖率
make check             # fmt + architecture + api-check + docs-check + migration-check + vet + lint + test + comments

npm --prefix frontend run typecheck
npm --prefix frontend test
npm --prefix frontend run build
./scripts/docker-full-test.sh
```

> 运行前端 `vitest` 时请使用 Node.js 24（`jsdom` 依赖要求较新的 `require(esm)` 支持）。测试必须使用本地 fixture、`httptest` 与模拟数据，严禁使用真实凭据。

## 常见问题

### 首次打开页面如何初始化管理员

服务启动后打开管理页面，若尚无管理员，设置并确认至少 8 位密码即可创建 `admin` 并自动登录。Docker Compose 需配置非空 `XIANYU_ADMIN_PASSWORD`。无头环境或重置密码可使用：

```bash
go run ./cmd/server -init-admin -db data/xianyu_data.db -admin-password 'new-password'
```

### PostgreSQL 连接失败

确认 `POSTGRES_DB`、`POSTGRES_USER`、`POSTGRES_PASSWORD` 与 `DATABASE_URL` 一致；Compose 内网主机名为 `postgres` 而非 `localhost`；密码含 `@`、`:`、`/`、`#` 时需 URL 编码。

### Chromium 或 Playwright 初始化失败

优先使用官方镜像或桌面安装包（已内置匹配的 driver 与 Chromium）。源码运行需可下载依赖，或配置 `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` 与 `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1`。容器环境需保证共享内存充足并挂载可写的 `browser_data` 卷。

### 账号掉线、主动开聊熔断或需要安全验证

请查看「账号管理」状态、续期日志以及「运行日志 → 恢复与核对」。遇到短暂 `RGV587` 限流只会进入较短冷却（未传 `seller_id` 时还会回退内置浏览器读取 `seller_id`）；真正的安全验证或会话失效会触发落库的 24 小时 `blocked_risk` 熔断（到期自动恢复，错误响应返回剩余冷却秒数，管理员也可通过 `POST /api/v1/admin/chat/proactive/blocks/{account_id}/reset` 或聊天页弹窗按钮手动解除）。请勿在多个实例中同时运行同一账号。

### 修改或丢失 `XIANYU_DATA_KEY`

已加密凭据无法在缺少原密钥的情况下解密。请从备份恢复原密钥；无法找回时需重新登录并录入受保护密钥。

## 安全建议

- 仅通过 HTTPS 暴露管理后台并限制来源 IP。
- 管理员、数据库、GHCR、AI、SMTP 与通知渠道使用独立强口令。
- 固定 `XIANYU_DATA_KEY` 并与数据库备份分开离线保存。
- 严禁提交 `.env`、数据库文件、Cookie、二维码、日志、浏览器目录、API Key 或 Webhook Token。
- 生产环境固定镜像版本或 SHA 标签，并定期演练数据库恢复。
- 安全漏洞请通过 [SECURITY.md](SECURITY.md) 私密上报。

## 贡献

提交 Issue 或 Pull Request 前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md)、[行为准则](CODE_OF_CONDUCT.md) 与 `AGENTS.md`。提交前请确保通过 `make check` 与前端测试（接口或 UI 变更需同步通过 `api:check` 与 `typecheck`），遵守 `docs/architecture/comment-standard.md` 的中文注释规范，并移除一切真实账号、Cookie、订单、卡密、密钥或本机路径。

## 开源协议

基于 [Apache License 2.0](LICENSE) 许可。分发原作或衍生作品时请保留 [NOTICE](NOTICE) 及相关声明，并明确标注修改过的文件。

## 免责声明

本项目提供技术研究与自托管管理能力，不保证兼容闲鱼未来变更，也不对账号风控、业务连续性或数据完整性作任何保证。使用者须自行承担合法合规、平台规则遵守、账号授权、备份、账号限制、交易纠纷及数据丢失等全部责任；禁止用于垃圾信息、欺诈、未授权访问或违法活动。
