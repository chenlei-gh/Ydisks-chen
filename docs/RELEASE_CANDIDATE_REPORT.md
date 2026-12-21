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
| Chromium/Playwright | 浏览器缓存缺失：`~/Library/Caches/ms-playwright-go/1.61.1` 只有 driver（node + package），没有 Chromium/Chromium headless shell；`~/Library/Caches/ms-playwright` 无浏览器目录 |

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

## 4. 未完成或失败的本地检查

| 命令 | 退出码 | 现象 | 原因 | 处理 |
|---|---|---|---|---|
| `make smoke` | 2 | `冒烟失败: 等待服务就绪: 1m30s 内健康检查未通过`；服务日志 `启动生命周期组件 "browser" 失败: context canceled`；退出码 1 | 本机缺少 Chromium/Playwright 浏览器运行时，服务保持默认浏览器自动化启动时无法就绪；按仓库规则不得擅自加 `-no-browser` | 未改用 `-no-browser`；已记录为环境限制，由 CI `smoke` job（安装 Playwright 驱动、Chromium 与系统依赖）覆盖 |
| `make cover-browser` | 未运行 | — | 同上，无 Chromium | 未执行，不声称通过 |

## 5. CI 证据边界

- `main` 的 push 不触发 `ci.yml`（仅 `pull_request`、`dev` 分支 push、`workflow_dispatch`）。本次改动在当前工作区尚未形成 PR；CI 结果需在提交推送并触发 `ci.yml`（或提 PR）后补充，当前不把旧 PR 的 CI 当作本次新增测试的 CI 证据。
- 阶段 5 七个 PR 的合并前 CI 结果已记录在 `ROADMAP.md`「2026-12-21 阶段 5 七个 PR 合并记录」，但那覆盖的是各 PR head 的内容，不包含本阶段新增的 `restart_recovery_test.go` 与契约覆盖修复。
- 已有非质量门禁失败：`sync-wiki.yml` 在“提交并推送 Wiki”步骤 exit 128，为既有 Wiki 同步权限/配置问题，与代码质量门禁无关。

## 6. 未验证项

1. **MySQL / PostgreSQL 本地实测**：本机无 Docker/可用外部数据库，阶段 6.3 的多方言结论依赖既有 CI `multidb` job（`make test-multidb`，`REQUIRE_MULTIDB=1`）；本次新增的 SQLite 文件重开测试未在 MySQL/PostgreSQL 上复跑。
2. **真实闲鱼平台行为**：真实账号登录/续期、真实订单 WebSocket 事件、砍价/免拼/自动发货、商品发布与图片上传、滑块验证码等均未执行，见 `docs/REAL_PLATFORM_VERIFICATION.md`。
3. **浏览器集成/冒烟**：因缺少 Chromium 未执行（见第 4 节）。
4. **阶段 5.7 / 5.9 遗留**：AI 预算执行、按会话调用次数/耗时限制、价格计算、用量 UI 未实现，预算耗尽测试未补齐；`ROADMAP.md` 中保持 `[~]`。

## 7. 已知限制

- 无平台幂等键或按客户端请求 ID 查询能力，不能宣称远端 exactly-once；`started`/`unknown` 只能阻止自动重发并等待人工核对。
- 图片上传与类目准备发生在最终创建闸门之前，失败可能留下远端孤立图片资源；平台未证实提供回收接口。
- 批量上传目录过期清理由批量预检 HTTP 请求触发，不是独立定时任务。
- 单商品发布页的跨标签页协调依赖浏览器 Web Locks（PR #22），不同浏览器/设备上相同内容不视为同一操作。
- 人工回复写入 AI 历史与聊天消息送达状态不是同一事务，历史写入失败只告警不阻断已成功发送。
- 本地浏览器缺运行时导致 `make smoke` / `make cover-browser` 未执行。

## 8. 迁移与回滚风险

- 迁移：当前三方言最新迁移到 `00063`（`00061` 会话回复模式、`00062` AI 用量、`00063` 最大输出 token）。SQLite 本地全新库迁移与 `TestMigrate_AppliesCleanSchema` 通过；MySQL/PostgreSQL 迁移一致性依赖 CI `multidb` job，本地未实测。
- 迁移失败/版本不一致时应用启动会 fail-closed，不回退旧 schema；回滚需使用数据库备份恢复，不能只回滚二进制（新增列/表不会被旧二进制理解）。
- 新迁移均为增量列/表，未见破坏性删列；`00008_drop_dead_schema.sql` 等历史迁移保持原样。
- 回滚代码：阶段 6 只新增测试与文档并修正契约测试注册，无生产业务逻辑改动，回退范围小；契约测试注册回退会使 `make api-check` 重新失败（仅门禁，不影响运行时）。

## 9. 结论

- 本地可执行的 Go、前端、lint、vet、注释、架构、OpenAPI、文档检查和覆盖率均已通过。
- `make smoke` 与浏览器覆盖率因本机无 Chromium 未通过/未执行，MySQL/PostgreSQL 与真实平台未本地验证；这些边界已明确披露，待具备相应环境或授权后补证。
- 在补齐上述外部环境证据前，本候选不宜对外宣称已完成真实平台或全方言发布验证。
