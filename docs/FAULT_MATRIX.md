# 系统级故障矩阵

> 对应 `ROADMAP.md` 阶段 6.1。范围：自动化发货、库存/卡密、订单、商品发布（单商品 + 批量）、AI 客服、聊天、数据库与进程生命周期。
> 口径说明：**已有测试证据** 只列出仓库中存在的自动化测试名称与包路径；**验证状态** 区分本地 SQLite 实测、CI 多数据库回归（MySQL/PostgreSQL 仅在 CI 或提供外部 URL 时执行）与未验证场景。本文件不替代运行结果；真实闲鱼平台验证仍暂停（见 `REAL_PLATFORM_VERIFICATION.md`）。

## 1. 场景总览（统一故障类别）

| 故障类别 | 含义 | 目标行为 |
|---|---|---|
| 本地提交失败 | 数据库写入、事务提交或状态收口失败 | 回滚或保留可重试事实，不产生半成品状态 |
| 进程中断/重启 | 进程在最终外部副作用之前、之中或之后硬退出 | 重启后按持久化检查点恢复；未知结果隔离人工核对 |
| 响应丢失/超时 | 外部请求可能已到达平台但本地未取得明确结果 | 未知结果隔离为 `unknown`/`needs_review`，不得自动重放 |
| 租约过期 | worker 失联、租约到期 | 新 worker 接管并 fencing 旧执行者 |
| 多实例并发 | 多 worker/多请求同时处理同一资源 | 数据库行级条件更新或锁顺序串行化 |
| 旧执行者写入 | 旧 attempt/token/版本在接管后继续写入 | 旧执行者被拒绝，不得覆盖新状态 |
| 重复事件/回调 | 相同 WS 消息或重复请求多次到达 | 幂等键/触发键去重，只执行一次 |
| 重试竞争 | 自动重试与恢复扫描、人工操作同时触发 | 条件领取与状态迁移保证单一执行者 |
| 未知结果隔离 | 可能已产生外部副作用的失败 | 进入人工核对，禁止自动重试/自动重发 |
| 库存预占/释放/补偿 | 发卡前预占、发送失败释放、成功或补发结算 | `reserved -> sold`，可幂等释放，未知结果保留预占 |
| 浏览器并发 | 同浏览器多标签页对相同发布内容操作 | 标签页间协调；服务端仍以 operation ID 与指纹去重 |

## 2. 分域故障矩阵

### 2.1 自动化发货（自动化中心 / 运行与动作）

| 场景 | 预期处理 | 已有测试证据 | 验证状态 | 缺口/边界 |
|---|---|---|---|---|
| 重复付款 WS 事件 | 同一订单只发卡/确认一次 | `internal/automation/center_test.go`：`TestCenterOrderPaidFetchesOrderDetailMatchesSpecAndQuantity`、`TestCenterOrderPaidSendsCardBeforeConfirmShipment` | 本地单测通过；CI Go job 覆盖 | 模拟发送器，不是真实平台 E2E |
| 动作前/后本地提交失败 | 事务回滚或保留检查点；不进入下一动作 | `internal/db/fault_injection_framework_test.go` + `fault_scenarios_business_test.go`（`TestFaultInjectionAutomationTemplatesCards`） | 本地 SQLite 故障注入实测通过 | 注入点为 SQLite 驱动层；MySQL/PostgreSQL 未做同等注入 |
| 运行租约过期/旧 attempt 写入 | 旧 attempt 无法续租、启动动作、写终态或隔离 | `internal/db/automation_execution_lease_test.go`：`TestMultiDB_AutomationExecutionLease`；`internal/db/automation_test.go`：`TestAutomationRunAttemptFencesStaleWorker` | 本地 SQLite 实测通过；多数据库由 CI `TestMultiDB_*` 覆盖 | 依赖真实外部平台时未知结果仍只能人工核对 |
| 失败运行的安全重试与禁止重试 | `safe_retry` 可恢复；`no_retry` 不自动重试；重试延迟生效 | `internal/db/automation_test.go`：`TestAutomation_TryStartRunRecoversStaleAndUnsentFailedRuns`、`TestAutomation_NoRetryFailureIsNotRecovered` | 本地 SQLite 实测通过 | 仅本地状态机语义 |
| 未知发卡/后续确认结果 | 进入 `needs_review`，不得 `continue`，需人工核对；凭证保留至取消 | `internal/db/automation_test.go`：`TestAutomationUnknownDeliveryResultBlocksContinueAndCancelClearsProof`、`TestAutomationQuarantinePreservesDeliveryProofUntilCancel` | 本地 SQLite 实测通过 | 真实验证需真实订单流程 |
| 身份/归属不一致的恢复 | 账号→订单锁；旧归属恢复不覆盖；重开运行要求原代次 | `internal/db/automation_recovery_catchup_coverage_more_test.go`：`TestReopenRunForRecoveryRequiresUnchangedAttempt`、`TestReopenRunForRecoverySerializesSameOrder`；`internal/db/orders_ownership_test.go`：`TestMultiDB_OrderOwnershipRecovery` | 本地 SQLite 实测通过；多数据库由 CI 覆盖 | 平台侧幂等键未证实 |
| 退款/撤销后可安全取消的运行重放 | 仅在订单离开待发货且已确认发卡完成时允许恢复 | `internal/db/automation_refund_withdrawn_reclaim_test.go`：`TestRefundWithdrawnReleasesSafelyCanceledPaidRun` | 本地 SQLite 实测通过 | 仍需真实平台订单状态验证 |
| 延迟/兜底任务租约竞争 | 同一任务只能被一个 worker 领取，旧版本租约失效 | `internal/db/automation_test.go`：`TestDeferredTaskFencingRejectsStaleWorker`（见 automation 测试目录）；本阶段新增 `TestSQLiteFileReopenDeferredTaskLease` | 本地 SQLite 实测通过 | 跨进程租约依赖数据库时间，无分布式时钟校正 |
| 待发货兜底扫描不抢跑 | 只处理持久化事实允许的订单；不调用免拼接口 | `internal/db/automation_recovery_catchup_coverage_more_test.go`、`internal/db/automation_recovery_pending_ship.go` 相关测试 | 本地 SQLite 实测通过 | 业务顺序规则由代码与测试共同守护，真实平台行为未验证 |
| 发货凭证静态加密 | 启用 `XIANYU_DATA_KEY` 时密文落库，无密钥时 fail-closed | `internal/db/automation_test.go`：`TestAutomationDeliveryProofIsEncryptedAndRestored`、`TestAutomationDeliveryProofWithoutConfiguredKeyFailsClosed` | 本地 SQLite 实测通过 | 密钥轮换流程未在本阶段验证 |

### 2.2 库存/卡密

| 场景 | 预期处理 | 已有测试证据 | 验证状态 | 缺口/边界 |
|---|---|---|---|---|
| 发卡前批量预占 | 写入 `reserved` 台账，库存只从预占后的可用量计算 | `internal/db/card_sale_records_test.go`：`TestCards_ReserveBatchDataWritesReservedRecord`、`TestCards_MarkSaleRecordsSoldAndCounts` | 本地 SQLite 实测通过；`TestMultiDB_CardSaleLedger` 由 CI 运行 | 远端发卡结果未知时不能靠回滚数据库补救 |
| 发送前失败释放预占 | 释放后库存恢复且记录删除，重复释放幂等 | `TestCards_ReleaseBatchDataRestoresStockAndDeletesRecord`、`TestCards_ReleaseBatchDataIsIdempotent`、`TestMultiDB_CardSaleReleaseIsIdempotent` | 本地 SQLite 实测通过；多数据库由 CI 覆盖 | 无 |
| 发送结果未知 | 保留 `reserved`，等待人工核对或补发完成结算 | `internal/automation/card_sale_ledger_test.go`：`TestDataCardDeliveryUncertainKeepsReservedLedger`；`internal/db/card_sale_records_test.go`：`TestMultiDB_CardSaleReplayCompletionSettlesReserved` | 本地 SQLite 实测通过；多数据库由 CI 覆盖 | 不可宣称远端 exactly-once |
| 成功收口时结算台账失败 | 运行终态与台账结算在同一事务内回滚/成功 | `TestAutomationFinishRunSettlesReservedRecords`、`TestAutomationCompleteDeliveryReplayRecoversFailedMarkSold` | 本地 SQLite 实测通过 | 仅本地 SQLite 故障路径，多数据库未做同等注入 |
| 发送时锁持有 | 发卡外部发送前释放库存锁，避免持锁做外部 I/O | `internal/automation/action_executor_test.go`：`TestSendDataCardReleasesInventoryLockBeforeExternalSend` | 本地单测通过 | 无 |
| 条件库存更新并发 | 并发改库存不会丢更新/负库存 | `internal/db/coverage_gap_test.go`：`TestMultiDB_CardConditionalUpdateAndMetadata` | 多数据库测试由 CI 运行（SQLite 本地通过） | — |

### 2.3 订单

| 场景 | 预期处理 | 已有测试证据 | 验证状态 | 缺口/边界 |
|---|---|---|---|---|
| 订单写入事务失败/回滚 | 调用方事务回滚不留下半成品 | `internal/db/orders_delivery_test.go` 中的事务回滚测试；`fault_scenarios_business_test.go`：`TestFaultInjectionItemsOrdersMessaging` | 本地 SQLite 实测通过 | 多数据库事务回滚语义依赖 CI |
| 订单归属修复（买/卖账号错绑） | 保留历史高级状态；拒绝有外部动作痕迹的迁移；拒绝旧快照重放 | `internal/db/orders_ownership_test.go`：`TestMultiDB_OrderOwnershipRecovery`、`TestOrderOwnershipRecoveryUnsafe`、`TestOrderOwnershipRecoveryPreservesNotificationHistory` | 本地 SQLite 实测通过；多数据库由 CI 覆盖 | 真实平台订单状态变化未验证 |
| 退款/撤回状态恢复 | 仅在快照证明时恢复 `pending_ship` | `internal/db/orders_status_snapshot_test.go`：`TestOrderUpsertRefundWithdrawnRestoresPendingShipOnlyFromSnapshot` | 本地 SQLite 实测通过 | 无 |
| 待发货兜底缺失付款运行 | 仅对可确认订单创建或恢复运行 | `internal/db/automation_recovery_catchup_coverage_more_test.go`：`TestPendingShipOrdersWithoutPaidRunAfter*` | 本地 SQLite 实测通过 | 真实 WS 事件缺失场景未做 E2E |
| 订单恢复集成 | 恢复流程在 `OrderRecovery` 中按订单事实执行 | `internal/adapter/order_recovery_integration_test.go`：`TestOrderRecoveryIntegration*` | 本地测试通过（测试替身/本地 DB） | 不证明真实平台消息时序 |

### 2.4 商品发布（单商品）

| 场景 | 预期处理 | 已有测试证据 | 验证状态 | 缺口/边界 |
|---|---|---|---|---|
| 状态顺序迁移 | 只允许 `prepared -> started -> remote_confirmed -> local_confirmed`；禁止重复 `started` | `internal/db/single_publish_operations_test.go`：`TestSinglePublishOperationsStateTransitions`、`TestMultiDB_SinglePublishOperationsStateTransitions` | 本地 SQLite 实测通过；多数据库由 CI 覆盖 | — |
| 远端结果未知隔离 | `started -> unknown` 后不能再次 `MarkStarted` | `TestSinglePublishOperationsUnknownCannotBeStartedAgain` | 本地 SQLite 实测通过 | 无平台幂等键，未知只能人工核对 |
| 远端确认后本地收口失败/恢复 | 保留 `remote_confirmed`，重试只恢复本地 Upsert | PR #9 相关测试；`docs/SINGLE_PUBLISH_REPLAY_GUARD.md` 记录 | 本地测试通过 | 真实平台行为未验证 |
| 进程中断/重启恢复 | 真实 SQLite 文件关闭重开后保持状态隔离、唯一操作 ID 仍冲突、`unknown` 不可重开 | 本阶段新增 `internal/db/restart_recovery_test.go`：`TestSQLiteFileReopenPublishRecovery` | 本地 SQLite 实测通过 | 仅 SQLite 文件重开；MySQL/PostgreSQL 连接池重启未模拟 |
| 同浏览器多标签页同商品协调 | 标签页间协调，避免重复发布意图 | PR #22；`internal/db/publish_batches_test.go` 等与前端测试 | 本地前端测试 + CI 通过 | 不同浏览器/设备相同内容不视为同一操作 |
| 最终请求闸门超时/响应丢失 | 闸门已通过后结果不明确进入隔离，不自动重发 | `TestSinglePublishOperationsUnknownCannotBeStartedAgain`；`docs/SINGLE_PUBLISH_REPLAY_GUARD.md` 的适配器回归测试 | 本地测试通过 | 平台端前准备步骤（图片上传/类目）失败可能留下孤立远端资源 |

### 2.5 商品发布（批量）

| 场景 | 预期处理 | 已有测试证据 | 验证状态 | 缺口/边界 |
|---|---|---|---|---|
| 批次领取并发互斥 | 同一批次仅一个 worker 获得租约 | `internal/db/publish_batches_test.go`：`TestPublishBatches_ClaimsAreAtomicAndLeaseCanBeRecovered` | 本地 SQLite 实测通过 | — |
| 租约到期接管 | 旧 worker token 失效；`remote_started` 且无 ItemID 行转 `uncertain_remote`；已有 ItemID 行保留检查点 | `internal/db/item_publish_batches_recovery_test.go`：`TestPublishBatchLeaseTakeoverPreservesRemoteOutcome`；`internal/adapter/item_batch_post_publish_recovery_integration_test.go`：`TestBatchRunnerCompletesPostPublishCheckpointAfterLeaseTakeover` | 本地 SQLite 实测通过 | 部分集成测试使用测试替身写入真实 DB |
| 旧 token 收口/失败写入 | 旧 worker 不能 finalize/fail 已被接管的批次 | `internal/db/item_publish_batches_lease_test.go`：`TestFailClaimedBatchRequiresCurrentWorker`；`publish_batches_test.go`：`TestPublishBatchFinalizersFenceStaleWorker` | 本地 SQLite 实测通过 | — |
| 普通重试不重放未知结果 | `ResetFailed` 排除 `uncertain_remote` | `TestPublishBatchLeaseTakeoverPreservesRemoteOutcome` | 本地 SQLite 实测通过 | 无 |
| 远端成功检查点后的本地恢复 | 保存 ItemID 后不再调用远端，只完成本地收口 | `internal/server/publish_batch_run_test.go`：`TestPublishBatchRetryResumesSavedRemoteResultWithoutPublishingAgain`、`TestPublishBatchRecoveryAutomaticallyResumesInterruptedRow` | 本地测试通过 | 真实平台发布未验证 |
| 进程中断/重启恢复 | 真实 SQLite 文件重开后保留三种行状态并隔离未知行 | 本阶段新增 `TestSQLiteFileReopenPublishRecovery` | 本地 SQLite 实测通过 | 连接池崩溃语义依赖 SQLite WAL |
| 取消/中断收口保留检查点 | 取消不会丢弃远端已保存检查点 | `internal/db/publish_batches_test.go`：`TestPublishBatchCancelPreservesRemoteCheckpointBeforeFinalizing` | 本地 SQLite 实测通过 | — |
| 图片目录删除失败可重试 | 删除失败保留数据库路径/批次，供 7 天扫描重试 | PR #8：`TestItemBatchRepositoryPreservesUploadPathWhenRemovalFails` 等 | CI 通过 | 过期清理由 HTTP 预检触发，无独立定时任务；远端图片无回收契约 |

### 2.6 AI 客服

| 场景 | 预期处理 | 已有测试证据 | 验证状态 | 缺口/边界 |
|---|---|---|---|---|
| AI 瞬时错误有限重试 | 仅对瞬时网络错误和 429/500/502/503/504 最多重试一次，遵守 `Retry-After` 与总超时 | `internal/engine/ai_retry_test.go`：`TestAIRetryRetriesTemporaryStatusesOnce`、`TestAIRetryRetriesTransientNetworkError`、`TestAIRetryHonorsRetryAfter`、`TestAIRetryStopsWhenContextIsCancelled`、`TestAIRetryDoesNotReplayUnrewindableRequest` | 本地单测通过；CI 覆盖 | 无跨模型降级重试 |
| AI 认证/额度失败不重试 | 不重试，直接返回可分类失败 | `TestAIRetryDoesNotRetryQuotaOrAuthenticationFailures` | 本地单测通过 | 无 |
| 买家图片下载限制 | 拒绝回环/跨主机重定向，限制 5 MiB/16 MP/JPEG-PNG，失败降级为文本 | `internal/engine/ai_image_test.go`：`TestDownloadBuyerImageDataURLRejectsLoopback`、`TestDownloadBuyerImageDataURLRejectsCrossHostRedirect`、`TestDownloadBuyerImageDataURLRejectsInvalidAndOversizedImages`、`TestBuyerImageFallbackTextPreventsGuessing` | 本地单测通过 | 仅读取配置头做像素限制，非完整恶意图片解码验证 |
| Prompt 注入边界 | 商品资料数据化隔离、买家文本保持 user 角色、图片按不可信规则处理 | `internal/engine/ai_image_prompt_boundary_test.go`：`TestBuyerImagePromptInjectionStaysInUserMessage`；`internal/engine/ai_test.go`：`TestPromptDataValuesCannotBreakOutOfProductContext` | 本地单测通过 | 模型侧行为依赖供应商 |
| 上下文预算 | 最多 10 条历史、单条 2000 rune、总 8000 rune，保留最近完整消息 | `internal/engine/ai_test.go`：`TestBoundAIConversationHistoryRespectsMessageAndTotalBudgets` | 本地单测通过 | 字符代理不是精确 tokenizer token 计数 |
| 用量账本失败 | 记录用量失败不阻塞回复；用量表不含提示/回复/密钥/完整 URL | `internal/engine/ai_usage_test.go`：`TestAIProviderNameStoresOnlyHost`、`TestAIUsageErrorKindUsesBoundedCategories` | 本地单测通过 | 无 |
| AI 调用预算耗尽 | 每次实际出站尝试前在短事务内预留；次数或累计耗时达上限时不发出模型请求，静默降级到默认回复且不写用量账本 | `internal/engine/ai_budget_test.go`：`TestAIBudgetPerChatCallLimitSkipsModelRequest`、`TestAIBudgetDurationLimitExhaustedSkipsModelRequest`、`TestAIBudgetZeroLimitsKeepLegacyBehavior`；`internal/db/ai_budget_test.go`：`TestAIBudgetReserveRejectsWhenCallLimitExceeded`、`TestAIBudgetReserveRejectsWhenDurationExhausted` | 本地 SQLite 单测通过；多方言迁移由 CI `multidb` 执行 | 本机未实测 MySQL/PostgreSQL |
| 预算阻止重试 | 重试同样消耗预算；重试被拒时返回首个真实响应，不把预算错误伪装成请求前耗尽 | `TestAIBudgetPerMessageCallLimitBlocksRetry`、`TestAIBudgetPerMessageDurationLimitAppliesAcrossAttempts`、`TestAIBudgetTransportWithoutHookKeepsRetryBehavior` | 本地单测通过 | 无 |
| 预算并发竞争 | 多个并发回复不能突破硬上限；结算只执行一次 | `TestAIBudgetConcurrentRepliesNeverExceedHardLimit`、`TestAIBudgetSettlesOnceOnEOFAndClose`；`internal/db/ai_budget_test.go`：`TestAIBudgetConcurrentReserveNeverExceedsHardLimit` | 本地 SQLite 单测通过 | 无 |
| 报文缺少消息/会话标识 | 使用 SHA-256 回退作用域，不跳过预算，数据库不保存原文 | `TestAIBudgetEmptyMessageIDStillEnforcesLimit` | 本地单测通过 | 同账号同文本的消息共享回退作用域 |
| 预算结算失败 | 保留预留（fail-closed），记录不含敏感内容的告警，后续请求被拒绝 | `internal/db/ai_budget_test.go`：`TestAIBudgetSettleFailureKeepsReservationFailClosed`；`internal/engine/ai_budget_test.go`：`TestAIBudgetSettleFailureLogsWarningWithoutSecrets` | 本地 SQLite 单测通过（故障注入框架仅支持 SQLite） | 结算失败残留的预留需等人工处理或账号删除 |
| 预算计数器累积 | 调度器随审计清理每天检查一次，删除超过 30 天未更新且无在途预留的计数行；审计清理失败不阻断 | `internal/db/ai_budget_test.go`：`TestMultiDB_AIBudgetPruneIdleCountersKeepsActiveAndReservedRows`；`internal/automation/audit_recorder_test.go`：`TestSchedulerPrunesIdleAIBudgetCountersWithAuditSweep` | 本机 SQLite 重跑通过；CI run `50777572321` 的 `make test-multidb` 成功 | 本机无 Docker，未在本机直接跑 MySQL/PostgreSQL；活跃会话不重置；有预留的行不清理 |
| 人工回复写入 AI 上下文失败 | 仅告警，不把已成功发送变成可重试错误 | PR #19 回归测试（`internal/engine` 相关） | CI 通过 | 人工回复与 AI 历史不是同一事务 |

### 2.7 聊天与人工接管

| 场景 | 预期处理 | 已有测试证据 | 验证状态 | 缺口/边界 |
|---|---|---|---|---|
| 自动回复与人工接管并发竞争 | 数据库行级串行化；人工模式先提交时自动回复 claim 失败 | `internal/db/chat_session_reply_mode_test.go`：`TestMultiDBChatSessionReplyModeAndClaim`、`TestMultiDBChatSessionReplyModeClaimRace` | 本地 SQLite 实测通过；多数据库由 CI 覆盖 | 已 claim 的回复允许完成，不中途取消 |
| 进程重启后人工接管保持 | 真实 SQLite 文件重开后 `manual` 模式仍拒绝自动回复 claim；切回 `auto` 后恢复 | 本阶段新增 `TestSQLiteFileReopenChatManualHandoff` | 本地 SQLite 实测通过 | 多进程共享 DB 的切换由 CI 多数据库测试覆盖语义 |
| 发送状态收敛 | 人工/自动发送记录从 `sending` 收敛为 `sent/failed/uncertain`，结果未知不误判失败 | `internal/db/reply_state_test.go`：`TestDefaultReplyClaimReclaimsExpiredPendingLease`、`TestDefaultReplySendingLeaseNeverReclaims`、`TestDefaultReplyUncertainFallbackBlocksExpiredReclaim` | 本地单测通过 | 图片上传与消息发送是两个独立外部副作用 |
| 默认回复租约过期 | 过期 pending 可重领；sending/uncertain 不可重领 | 同上 `reply_state_test.go` | 本地单测通过 | 无 |
| 会话删除与默认回复记录 | 清空历史水位，不破坏并发语义 | `internal/db/chat_session_deletion_test.go`、`chat_read_test.go` | 本地单测通过 | — |

### 2.8 数据库与进程/连接池

| 场景 | 预期处理 | 已有测试证据 | 验证状态 | 缺口/边界 |
|---|---|---|---|---|
| 进程中断后重启恢复 | 关闭并重开真实 SQLite 文件后检查点、凭证、租约 fencing、人工接管仍有效 | 本阶段新增 `internal/db/restart_recovery_test.go` 四个用例 | 本地 SQLite 实测通过 | 未模拟 MySQL/PostgreSQL 连接中断重连 |
| 迁移幂等 | 二次 `Open` 不重复执行迁移、不报错 | `internal/db/migrate_test.go`：`TestMigrate_AppliesCleanSchema` | 本地 SQLite 实测通过 | 多数据库迁移由 CI `multidb` job 执行 |
| 数据库操作/事务提交故障注入 | 在第 1..n 次数据库操作注入失败，覆盖回滚与错误路径 | `internal/db/fault_injection_framework_test.go` + `fault_scenarios_accounts_test.go` + `fault_scenarios_business_test.go` | 本地 SQLite 实测通过 | 仅 SQLite 驱动层注入 |
| 多方言一致性 | 关键状态迁移/条件更新/幂等释放三方言一致 | `internal/db` 下所有 `TestMultiDB_*`（含 `TestMultiDB_AutomationExecutionLease`、`TestMultiDB_CardSaleLedger`、`TestMultiDB_SinglePublishOperationsStateTransitions`、`TestMultiDB_AIBudgetPruneIdleCountersKeepsActiveAndReservedRows` 等） | SQLite 本机实测；MySQL 8.4 / PostgreSQL 17 由 CI run `50777572321` 的 `make test-multidb` 通过 | 不要求本机 Docker。故障注入和 SQLite 文件重开仍只覆盖 SQLite |
| 关闭后的数据库访问 | 对已关闭连接池的调用返回错误而不是 panic | `internal/db/closed_database_more_coverage_test.go` | 本地单测通过 | 无 |
| 凭证锁回收 | 空闲凭证锁条目可回收，防止泄漏 | `internal/db/store_lock_test.go`：`TestLockAccountCredentialsReclaimsIdleEntries` | 本地单测通过 | 无 |

## 3. 覆盖缺口汇总

1. **MySQL / PostgreSQL 不在本机复跑**：产品不计划用 Docker 运行，本机也不安装 Docker。6.3 接受 CI run `50777572321` 上的真实 MySQL 8.4 / PostgreSQL 17。故障注入和 SQLite 文件重开没有在这两种数据库上复刻。
2. **真实闲鱼平台行为未验证**：订单/商品创建/图片上传/WS 事件/滑块验证码等全部依赖真实平台，本轮不执行（见 `REAL_PLATFORM_VERIFICATION.md`）。
3. **进程硬中断的非 SQLite 语义**：新增测试用真实 SQLite 文件关闭重开模拟重启；MySQL/PostgreSQL 连接池中断与事务未提交回滚语义未在本地专项模拟。
4. **AI 预算的剩余缺口**：预算结算失败测试、预算计数器 30 天空闲清理、单价页面输入框已于 2026-12-21 补齐（见 ROADMAP 对应记录）。前端 jsdom 在 CI run `50770645579` 通过，本机 Node v20.18.0 仍无法运行。`PruneIdleCounters` 已改入 `TestMultiDB_`；本机 SQLite 重跑通过，CI run `50777572321` 的 `make test-multidb` 成功。结算失败的故障注入仍只支持 SQLite。
5. **远程图片清理**：主图/规格图上传在最终创建闸门之前，失败可能留下远端孤立资源；无平台回收契约。
6. **浏览器集成覆盖率**：补齐 Chromium 后 `make smoke` 通过。`make cover-browser` 退出码 2，冻结测试 `TestReferencePlaywrightSliderBrowserIntegration` 的实际耗时超过 1300ms；未改冻结实现或阈值，浏览器覆盖率不记为通过。
