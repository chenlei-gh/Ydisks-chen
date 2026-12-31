# 真实平台验证前置条件（阶段 6.7）

> 日期：2026-12-21。本文件只列需要真实闲鱼平台验证的项目及其前置条件；**在未获得明确授权或安全测试环境前，不执行任何真实交易、真实账号或真实商品发布操作**。本地 SQLite/CI 多数据库和模拟平台测试不能替代以下验证。

## 1. 通用前置条件

1. **明确授权**：由项目所有者书面（对话或工单）确认允许在指定账号上执行哪些操作及时间窗口；授权只对当次任务有效。
2. **测试账号与隔离**：使用专用测试闲鱼账号，不接真实买家或真实收入资金流；测试账号与生产账号分离，避免共享 Cookie/存储状态。
3. **可回滚与资金边界**：测试订单金额、库存、卡密内容和发货动作可控；出现异常时能暂停并人工处理，不允许批量或循环重试触碰风控。
4. **安全环境**：在本机或受控机器上运行，网络出口稳定；浏览器/滑块验证码依赖的 Chromium 与 Playwright runtime 已按 `cmd/browser-install` 安装并验证可启动。
5. **凭据保护**：Cookie/Token/密码不写入日志、通知、测试输出或提交；验证记录只保留脱敏结果。
6. **频率纪律**：遵守 `mtop` 账号级节流（请求起点间隔 ≥2 秒 + 随机抖动，后台 ≥5 秒）；遇到 `RGV587`/风控/会话过期/Token 耗尽立即停止本批次，不靠等待或冷却自动重放。
7. **人工核对通道**：准备人工核对入口，用于 `unknown`/`needs_review` 订单和发布操作收口。
8. **停止条件**：出现真实买家投诉、风控验证、非预期扣款或商品对外可见时立即停止并记录证据。

## 2. 需要真实平台验证的项目

| 项目 | 前置条件 | 验证方式 | 当前状态 |
|---|---|---|---|
| 账号登录与凭证续期（协议级续期、扫码登录） | 测试账号、明确授权、隔离环境 | 观察登录/续期流程、风控提示与状态落库 | 未执行 |
| 滑块验证码（已冻结行为） | Chromium + Playwright runtime、测试账号触发 | 按 `docs/slider-captcha-frozen-spec.md` 记录结果；不修改冻结实现 | 未执行（真号未授权；本地 Chromium 运行时已就绪） |
| 订单 WebSocket 事件（付款、待刀成、待发货） | 测试账号可接收真实订单事件 | 记录事件顺序、持久化阶段与运行恢复 | 未执行 |
| 砍价免拼与自动发货顺序 | 二人小刀测试订单、账号“自动免拼”与“自动确认发货”开关可控 | 验证免拼只在“待刀成”调用、发卡后才确认发货 | 未执行；不得用模拟事件冒充真实平台 |
| 卡密/模板自动发货与补发 | 测试订单、测试卡密库存 | 核对库存预占/结算、未知结果隔离与人工核对 | 未执行 |
| 单商品发布 | 测试账号、合法类目与测试图片 | 验证 `prepared -> started -> remote_confirmed -> local_confirmed`、`unknown` 隔离；确认平台是否支持幂等或按 operation ID 查询（当前证据不足） | 未执行 |
| 多规格/批量铺货 | 测试商品、测试图片 ZIP | 验证规格图片上传、SKU 组合、失败行隔离、租约接管与远端图片遗留情况 | 未执行 |
| 买家图片理解 | AI 提供商配置、真实买家图片消息 | 验证图片下载、降级文本与视觉模型行为 | 未执行 |
| 人工接管与 AI 上下文 | 聊天会话测试对象 | 验证会话模式切换、自动回复 claim 阻断与人工回复进入上下文 | 未执行 |
| 真实平台退款/取消/状态变化 | 测试订单状态可变更 | 验证兜底扫描不抢跑、未知结果不重放 | 未执行 |

## 3. 不需要真实平台的已覆盖项

- 自动化运行租约、尝试代次 fencing、延迟任务租约、库存预占/释放/结算、单商品账本状态迁移、批量发布行检查点与租约接管、人工接管并发 claim、真实 SQLite 文件重开恢复，均已由本地 SQLite 测试或 CI 覆盖，详见 `docs/FAULT_MATRIX.md`。
- 真实平台验证不替代这些本地测试；同样，本地测试也不证明平台行为。

## 4. 准备状态登记

- Chromium/Playwright runtime：**本地已就绪**（2026-12-31 实测：`~/Library/Caches/ms-playwright-go/1.61.1` 与 `~/Library/Caches/ms-playwright/{chromium-1228,chromium_headless_shell-1228,ffmpeg-1011}` 均存在，`make cover-browser` 通过，`34.480s` / `64.0%` 语句覆盖率；真实平台滑块仍未实测）。
- 测试账号与授权：**未提供**。
- MySQL/PostgreSQL：本地 Docker 不可用，需 CI `multidb` 或外部实例。

在以上前置条件满足并获得明确授权前，不执行真实交易操作。

## 5. P0 真号最小闭环实测顺序与抓包核对清单（2026-12-31 补齐）

> 本节服务于 `docs/architecture/resale-roadmap.md` §10.4 的 **P0** 门禁。执行前必须已具备：专用测试闲鱼账号、明确书面授权窗口、本机已就绪的 Chromium/Playwright runtime（第 4 节）。**全程严格串行、每步仅 1 次请求，遵守账号级节流（≥2s + 抖动；后台 ≥5s）；任一步触发 `RGV587`、会话过期或非预期结果立即中止并记录脱敏证据。**

### 5.1 本地启动与账号接入（写操作前）

1. 按仓库默认方式启动（**禁止**加 `-no-browser`）：
   ```bash
   go run ./cmd/server -db data/xianyu_data.db -addr 127.0.0.1:59188
   ```
2. 首次启动在浏览器完成管理员密码初始化，通过 `http://127.0.0.1:59188/health` 确认服务健康。
3. 使用**专用测试闲鱼账号**完成扫码登录；检查日志无 Cookie/Token/密码明文，并记录是否触发滑块及冻结实现结果。

### 5.2 八项协议能力最小实测顺序（由读到写、逐项单次）

| 顺序 | 能力 | 代码与真实接口（已核实） | 最小验证动作（限 1 次） | 通过标准与回滚 |
| --- | --- | --- | --- | --- |
| 1 | 行情搜索（读） | `internal/xianyu/mtop/market_search.go`（`mtop.taobao.idlemtopsearch.pc.search`） | 搜 1 个低敏关键词、取第 1 页 | 返回 `SUCCESS` 且样本结构正常解析；无副作用 |
| 2 | 已售订单同步（读） | `internal/xianyu/mtop/sold_orders_standard.go`（`mtop.taobao.idle.trade.sold.get`）+ `order_detail.go`（`mtop.idle.web.trade.order.detail`） | 拉取测试账号当前已售列表 1 次；若有测试单再查详情 1 次 | 空列表或正常列表均不报错；**同时记录 `logisticsDO` 的脱敏字段形态（供 §5.4 核对）** |
| 3 | 图片上传（写-媒体） | `internal/xianyu/mtop/chat_media.go` 复用 `publish.go`（`https://stream-upload.goofish.com/api/upload.api`） | 上传 1 张测试占位图 | 返回有效图片 URL 与宽高 |
| 4 | 商品发布（写） | `internal/xianyu/mtop/publish.go`（`mtop.taobao.idle.kgraph.property.recommend` + `mtop.idle.pc.idleitem.publish`） | 发布 1 条明显标注「测试勿拍」的测试商品（合法类目、低风险图文） | 账本完成 `prepared -> started -> remote_confirmed -> local_confirmed`，后台可见商品 ID |
| 5 | 商品改价/编辑（写） | `internal/xianyu/mtop/item_edit.go`（`mtop.idle.pc.idleitem.editDetail` + `mtop.idle.pc.idleitem.edit`） | 对步骤 4 测试商品做 1 次小幅改价 | 平台端回读确认价格已变更（留意路线图偏离 20 回读盲区，须人工在闲鱼端核眼） |
| 6 | 商品下架（写-清理） | `internal/xianyu/mtop/downshelf.go`（`mtop.taobao.idle.item.downshelf`） | 立即下架步骤 4 测试商品 | 闲鱼端确认商品已下架，不对外暴露 |
| 7 | AI 全场景客服与发消息/图片（写-会话） | `internal/engine/reply.go` + `account.go`（`MessageAggregateWindow = 2500ms`）+ `chat_media.go`（`mtop.taobao.idlemessage.pc.user.query`） | 用另一测试号发 2 条连续文本（2.5s 内），**无匹配关键词规则**；再测 1 次发图 | 窗口聚合后 AI 自动直发 1 次、不泄漏底价/越权承诺；发图对方可见 |
| 8 | 未付款改价与虚拟发货（写-交易，可选） | `internal/xianyu/mtop/adjust_price.go`（`mtop.taobao.idle.trade.user.adjust.price`）+ `consign.go`（`mtop.taobao.idle.logistic.consign.dummy`） | 仅在测试号拍下可控测试订单时执行：未付款改价 1 次；付款后仅对**虚拟/无需物流测试单**确认发货 1 次 | 订单金额按目标变更；发货后闲鱼端状态流转正确；**实物订单严禁调用 `consign.dummy`** |

### 5.3 一次真实测试订单附带的 P4（厂家直发）抓包核对项

若步骤 8 使用了一笔真实测试订单，**仅在同一次抓包中顺带核对以下字段（不额外发 MTOP 请求，日志与文档只记录结构与脱敏结论，严禁落盘真实姓名/手机号/地址）**：

1. `mtop.taobao.idle.trade.sold.get` 返回的 `logisticsDO`：`fullName`、`mobilePhone`、`prov`/`city`/`area`/`address` 是否为明文、星号脱敏，还是**隐私虚拟号（含分机号）**。
2. `mtop.idle.web.trade.order.detail` 是否包含收货地址或虚拟号字段（当前源码 `order_detail.go` 未解析）。
3. 闲鱼网页/App 端手工填写真实「快递公司 + 运单号」发货时，抓包记录真实的实物物流发货 MTOP `api` 名称、版本与请求载荷结构（仅留字段名与枚举示例，用于后续 P4 门禁通过后的切片 1 设计）。

### 5.4 验证结果回填口径

实测完成后，仅向第 2 节表格及路线图 `§10.4` 回填以下脱敏信息：测试日期、每项结果（通过 / 失败 / 跳过）、失败的脱敏错误码（如 `RGV587` 或 `ret` 码）、发现的字段差异及测试商品是否已下架清理。
