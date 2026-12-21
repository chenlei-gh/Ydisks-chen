# 发布候选报告（阶段 6.6）

> 日期：2026-12-21。基线：`main` 原有 HEAD `c621d0a3`（本报告随本次阶段 6 提交一并提交）。本报告只记录实际执行过的命令和结果；未执行的检查明确列出，不把“测试文件存在”或“编译成功”当作运行通过。

## 1. 候选范围

- 阶段 1–5 已合并到 `main`（订单级互斥、未知结果隔离、卡密台账、批量发布恢复、单商品发布账本、AI 客服安全与人工接管等）。
- 阶段 6 新增：
  - `internal/db/restart_recovery_test.go`：真实 SQLite 文件关闭重开后的恢复测试（4 个用例）。
  - `internal/server/openapi_response_contract_test.go`：把 `TestChatSessionReplyModeEndpoint` 登记进 OpenAPI 成功契约覆盖，修复 `make api-check` 在独立进程运行时报告 `putApiV1ChatSessionsReplyMode` 缺少真实成功响应场景的问题。
  - `docs/FAULT_MATRIX.md`、本报告、`docs/REAL_PLATFORM_VERIFICATION.md`，以及 `ROADMAP.md` 阶段 6 记录。

## 2. 环境

| 项 | 值 |
|---|---|
| 主机 | macOS 27.0.1（Darwin 27.0.0，arm64） |
| Go | `go1.26.4 darwin/arm64` |
| Node.js | v24.11.1 |
| golangci-lint | v2.12.2 |
| `GOPROXY` | `https://goproxy.cn,direct` |
| 数据库 | 仅本地 SQLite 文件；Docker 不可用，未连接 MySQL/PostgreSQL |
| Chromium/Playwright | 首次 `make smoke` 时缓存缺失；执行 `go run ./cmd/browser-install` 后 `~/Library/Caches/ms-playwright` 已具备 `chromium-1228` 与 `chromium_headless_shell-1228`（driver `1.61.1` 已在 `~/Library/Caches/ms-playwright-go`） |

## 3. 已验证（本地实际运行）

| 命令 | 退出码 | 结果摘要 |
|---|---|---|
| `gofmt -l .` | 0 | 无输出（格式无差异） |
| `go vet ./...` | 0 | 无输出 |
| `golangci-lint run ./...` | 0 | `0 issues.` |
| `go run ./tools/commentlint -mode check -root .` | 0 | `commentlint: 通过（无缺少中文注释或模板化注释）` |
| `go run ./tools/architecturecheck` | 0 | `architecturecheck: 通过` |
| `go run ./tools/docscheck` | 0 | `docs-check: 通过` |
| `make api-check`（修复覆盖登记后） | 0 | `api-check: 通过`；4 个 server 契约测试全部 `ok` |
| `go test ./... -count=1`（修复覆盖登记前） | 0 | 全包通过（含 `internal/server`、`internal/db`、`tools/smoke` 等） |
| `go test ./internal/server -run '^TestOpenAPISuccessContractCoverage$' -count=1`（修复后） | 0 | `ok`（25.5s） |
| `go test ./internal/db -run 'TestSQLiteFileReopen' -count=1 -v` | 0 | 4/4 PASS：`TestSQLiteFileReopenAutomationRunRecovery`、`TestSQLiteFileReopenDeferredTaskLease`、`TestSQLiteFileReopenPublishRecovery`、`TestSQLiteFileReopenChatManualHandoff` |
| `make test-server-race` | 0 | `ok xianyu-go/internal/server (cached)` |
| `npm --prefix frontend run comments:check` | 0 | `commentlint: 通过` |
| `npm --prefix frontend run api:check` | 0 | 通过（OpenAPI 生成产物无漂移） |
| `npm --prefix frontend run typecheck` | 0 | `tsc --noEmit` 通过 |
| `npm --prefix frontend test` | 0 | 135 个测试文件 / 830 个测试全部通过 |
| `npm --prefix frontend run build` | 0 | 构建完成；`git status --short` 无 `internal/webui/static` 变更（嵌入式产物与源码一致） |
| `go build -o /tmp/stage6-server ./cmd/server` | 0 | server 二进制编译成功 |
| `make cover` | 0 | `total: (statements) 90.1%`（`cover.out` 为生成物，未提交） |
| `make cover-frontend` | 0 | statements 93.23%、functions 93.39%、lines 95.95%、branches 79.42%（`frontend/coverage/` 为生成物，未提交） |
| `python3 -m unittest discover -s scripts/ci -p 'test_*.py'` | 0 | 5 tests OK（CI 选择器脚本单测） |
| `go run ./cmd/browser-install` | 0 | 下载 Playwright 驱动的 Chromium、Chromium headless shell 与 ffmpeg 到 `~/Library/Caches/ms-playwright` |
| `make smoke`（补齐运行时后） | 0 | `冒烟通过`（真实二进制 + 临时 SQLite） |

## 4. 未完成或失败的本地检查

| 命令 | 退出码 | 现象 | 原因 | 处理 |
|---|---|---|---|---|
| `make smoke`（首次，补齐运行前） | 2 | `冒烟失败: 等待服务就绪: 1m30s 内健康检查未通过`；服务日志 `启动生命周期组件 "browser" 失败: context canceled` | 本机缺少 Chromium/Playwright 浏览器运行时 | 执行 `go run ./cmd/browser-install` 补齐运行时后重跑，已改为通过（见第 3 节） |
| `make cover-browser` | 2 | 冻结测试 `TestReferencePlaywrightSliderBrowserIntegration` 失败（`internal/browser/token_captcha_fallback_integration_test.go:125`）：`moves=85 duration_ms=1530 vertical_span=22 overshoot=7`；第一次并行运行时 `moves=127 duration_ms=2232`，单独重跑仍超上限 | 实际耗时超出冻结断言上限 1300ms；该测试与滑块实现属于冻结保护范围，本次不改阈值、不改实现 | 保留失败记录；不声称通过 |

## 5. CI 证据边界

- `main` 的 push 不触发 `ci.yml`（仅 `pull_request`、`dev` 分支 push、`workflow_dispatch`）。提交 `fc220c56` 推送后通过 `workflow_dispatch` 手动触发 `ci.yml`，run [`50743016380`](https://github.com/chenlei-gh/Ydisks-chen/actions/runs/50743016380) 结果：判断改动范围 `success`、Go 检查 `success`、冒烟测试 `success`、MySQL/PostgreSQL 多数据库回归 `success`；React 前端检查按改动路径跳过（`skipped`）。
- 阶段 5 七个 PR 的合并前 CI 结果已记录在 `ROADMAP.md`「2026-12-21 阶段 5 七个 PR 合并记录」，但那覆盖的是各 PR head 的内容，不包含本阶段新增的 `restart_recovery_test.go` 与契约覆盖修复。
- 已有非质量门禁失败：`sync-wiki.yml` 在“提交并推送 Wiki”步骤 exit 128，为既有 Wiki 同步权限/配置问题，与代码质量门禁无关。

## 6. 未验证项

1. **MySQL / PostgreSQL 本地实测**：本机无 Docker/可用外部数据库，阶段 6.3 的多方言结论依赖既有 CI `multidb` job（`make test-multidb`，`REQUIRE_MULTIDB=1`）；本次新增的 SQLite 文件重开测试未在 MySQL/PostgreSQL 上复跑。
2. **真实闲鱼平台行为**：真实账号登录/续期、真实订单 WebSocket 事件、砍价/免拼/自动发货、商品发布与图片上传、滑块验证码等均未执行，见 `docs/REAL_PLATFORM_VERIFICATION.md`。
3. **浏览器覆盖率**：补齐 Chromium 后 `make cover-browser` 实际运行，但在冻结滑块集成测试 `TestReferencePlaywrightSliderBrowserIntegration` 的实际耗时断言上失败（见第 4 节），故浏览器页面/CDP 覆盖率未取得通过结果。
4. **阶段 5.7 / 5.9 的剩余证据缺口**：预算结算失败测试、30 天空闲清理和单价输入框已补齐并推送。CI run `50769406037`（`9a71e5b6`）通过了 smoke、`make test-multidb`、`golangci-lint` 及 Go 静态门禁，但 Go 测试与 server race 被后续 push 取消；run `50770645579`（`15ad3618`）只证明前端 job（含 jsdom 与嵌入产物）通过。本机随后补跑 `go test ./... -count=1`（60 包）和 `make test-server-race` 通过。`PruneIdleCounters` 已改名为 `TestMultiDB_AIBudgetPruneIdleCountersKeepsActiveAndReservedRows`，本机 SQLite 重跑通过；MySQL/PostgreSQL 等待改名后的 CI `multidb`。`make smoke`、`make cover` 未在本轮重跑。

## 7. 已知限制

- 无平台幂等键或按客户端请求 ID 查询能力，不能宣称远端 exactly-once；`started`/`unknown` 只能阻止自动重发并等待人工核对。
- 图片上传与类目准备发生在最终创建闸门之前，失败可能留下远端孤立图片资源；平台未证实提供回收接口。
- 批量上传目录过期清理由批量预检 HTTP 请求触发，不是独立定时任务。
- 单商品发布页的跨标签页协调依赖浏览器 Web Locks（PR #22），不同浏览器/设备上相同内容不视为同一操作。
- 人工回复写入 AI 历史与聊天消息送达状态不是同一事务，历史写入失败只告警不阻断已成功发送。
- `make cover-browser` 在冻结滑块集成测试的实际耗时断言上失败，未修改冻结测试/实现；`make smoke` 在补齐 Chromium 运行时后已通过。

## 8. 迁移与回滚风险

- 迁移：当前三方言最新迁移到 `00064`（`00061` 会话回复模式、`00062` AI 用量、`00063` 最大输出 token、`00064` AI 调用预算：`ai_reply_settings` 新增四个预算列并创建 `ai_budget_counters`）。SQLite 本地全新库迁移与 `TestMigrate_AppliesCleanSchema` 通过（版本断言已更新为 64）；MySQL/PostgreSQL 迁移一致性依赖 CI `multidb` job，本地未实测。
- 迁移失败/版本不一致时应用启动会 fail-closed，不回退旧 schema；回滚需使用数据库备份恢复，不能只回滚二进制（新增列/表不会被旧二进制理解）。
- 新迁移均为增量列/表，未见破坏性删列；`00008_drop_dead_schema.sql` 等历史迁移保持原样。
- 回滚代码：阶段 6 本身只新增测试与文档并修正契约测试注册；阶段 5.7/5.9 新增的预算执行与用量 API 是独立增量（新表、新列、新端点，预算全为 0 时保持旧行为），回退范围限于这三个提交。契约测试注册回退会使 `make api-check` 重新失败（仅门禁，不影响运行时）。

## 9. 结论

- 本地可执行的 Go、前端、lint、vet、注释、架构、OpenAPI、文档检查和覆盖率均已通过。
- `make smoke` 在补齐 Chromium 运行时后通过；`make cover-browser` 在冻结滑块集成测试的实际耗时断言上失败（未修改冻结保护范围），不声称浏览器覆盖率通过。
- `ci.yml` 现已在 push `main` 时触发。run `50769406037`（`9a71e5b6`）证明 smoke、`make test-multidb` 和 Go 静态门禁通过，但完整 Go 测试/server race 被取消；run `50770645579`（`15ad3618`）只证明前端通过。本机已补跑 `go test ./...` 与 `make test-server-race`。真实闲鱼平台与 MySQL/PostgreSQL 本地实测仍未执行；`PruneIdleCounters` 的 SQLite 分支已重跑，非 SQLite 分支等待改名后的 CI `multidb`。
- 在补齐真实平台与浏览器覆盖率证据前，本候选不宜对外宣称已完成真实平台或全方言验证。
