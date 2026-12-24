# 转卖工作台路线图（成本驱动的中间商模式）

本文是「选品端 + 成交端」两线加强的唯一路线图与状态依据。

`refactoring-master-plan.md` 的六阶段已完成且不再开启新阶段入口；本文不修改、不重开、不改写其中任何阶段状态、验收命令或历史证据。旧六阶段成果是不可回退的架构基线，本文的所有批次都在该基线之上新增功能，不重新实施应用服务、数据库、生命周期或 React feature 化。

## 1. 目标与业务模型

让使用者在闲鱼上以中间商身份赚差价：自己收货、验货、上架，系统负责记账、定价、守住最低售价、接待、履约和毛利核算。

三条不可协商的前提：

1. 货必须先到使用者手里才能上架。系统不采购、不付款、不改地址让原卖家直发给买家。
2. 系统不自动买下任何商品，不调用买家侧下单与付款接口。
3. 全站商品搜索只作为手动行情工具，不做定时轮询、不做多关键词扫描、不自动翻页追新。

### 1.1 明确不做

| 项 | 原因 |
| --- | --- |
| 自动拍下、自动付款 | 会花掉使用者控制不了的钱；闲鱼无幂等键，接口返回不确定时无法回滚 |
| 买家侧下单接口与付款接口 | 现有 MTOP 客户端只有卖家侧端点；补购买流程等于让系统自动消费 |
| 定时扫货、多关键词轮询、自动翻页 | 违反 `AGENTS.md` 的 MTOP 频率约束：列表 × 逐条扇出是逻辑错误 |
| 把别人的在售链接转成自己的商品 | 货权不在自己手上，交不出货 |
| 住宅代理、多账号轮询对抗风控 | 属于与平台风控对抗，不是工程问题 |
| 改写冻结的滑块 CAPTCHA 文件 | `docs/slider-captcha-frozen-spec.md` 保护 |

## 2. 现状核实（2026-12-22 实测代码）

路线图区分「已有」与「要加」，以下为读代码确认的事实，不是推断。

### 2.1 已有能力

| 能力 | 位置 | 事实 |
| --- | --- | --- |
| 账号级 MTOP 节流器 | `internal/xianyu/mtop/pacer.go` | `NewPacer`；`WithBackgroundPacing` 标记后台批量 |
| 会话内商品查询 | `internal/xianyu/mtop/chat_items.go` | `SearchChatItems` 走 `mtop.taobao.idlemessage.pc.tool.item.search`，查对方或自己在售商品 |
| 卖家商品列表 | `internal/xianyu/mtop/client.go` | `ItemListAPI` = `mtop.idle.web.xyh.item.list` |
| 已售订单 | `internal/xianyu/mtop/sold_orders.go` | `SoldOrdersAPI` 与 `SoldOrdersStandardAPI`（个人号） |
| AI 议价控制 | `internal/db/ai_reply.go` | `max_discount_percent`、`max_discount_amount`、`max_bargain_rounds`、`ai_mode`；`auto_adjust_price_enabled` |
| AI 用量与预算 | 迁移 `00062`、`00064` | `ai_usage_records`（不含提示词与密钥）、`ai_budget_counters`、按会话/消息的调用次数与耗时上限 |
| 拍下未付款自动改价 | `internal/xianyu/mtop/adjust_price.go` | `AdjustOrderPriceContext` |
| 付款后发货、砍价免拼 | `internal/automation` | 顺序由 `AGENTS.md` 的不可变业务规则约束 |
| 批量铺货 | 迁移 `00057`、`00060` | 表格批量铺货、商品模板、单品发布操作记录 |
| 订单金额与销量 | 看板与订单仓储 | 可用于算同类目历史成交中位数 |

### 2.2 确认缺失（要加）

| 缺口 | 核实方式 | 影响 |
| --- | --- | --- |
| 全站商品搜索接口 | `grep` 全部 `ClientImpl` 方法与 `*API` 常量，无 `idlemtopsearch` | 选品端无行情数据来源 |
| 采购台账 | 无相关表与仓储 | 买入成本无处记录，无法算毛利 |
| 成本底价 | `ai_reply_settings` 只有折扣上限，无成本字段 | 议价只按比例让价，可能让破成本 |
| 快递单号字段 | `grep` 快递单号/物流单号/tracking/waybill，仅命中一处无关测试断言 | 无法用真实单号约束确认发货 |
| 采购单与销售单关联 | 无外键或关联表 | 出不了毛利 |
| 验货清单 | 无相关表与流程 | 货未验即可上架 |

## 3. 批次划分

四个批次，每批一条最终中文提交。批次内不得创建中间提交、切片交付或提前更新状态。

| 批次 | 名称 | 依赖 | 平台请求 |
| --- | --- | --- | --- |
| 第一批 | 采购台账与成本底价 | 无 | 零新增 |
| 第二批 | 手动行情搜索与选品池 | 无（可与第一批并行） | 新增 1 个手动端点 |
| 第三批 | 验货门禁、上架草稿与发货单号门禁 | 第一批 | 零新增 |
| 第四批 | 毛利核算、压货提醒与退货对账 | 第三批 | 零新增 |

### 3.1 第一批：采购台账与成本底价

目标：先止住亏损。买入成本算不清，议价就可能让破成本。

范围：

- 新增采购台账表：买入价、买入运费、买入时间、来源商品 ID 与链接、类目、成色备注、配件清单、目标售价、状态（待验货 / 已验货 / 已上架 / 已售出 / 已退回 / 已放弃）。
- 新增成本参数表或字段：卖出运费、平台服务费率、退货损耗比例、目标毛利。
- 计算最低售价必须解方程，不能把费率直接加到成本上：平台服务费与退货损耗都按售价比例收取，而售价本身是未知数。
  设固定成本 `C = 买入价 + 买入运费 + 卖出运费 + 目标毛利`，平台费率 `r`、退货损耗率 `l`，
  则 `售价 − 售价×r − 售价×l ≥ C`，即 `最低售价 = C ÷ (1 − r − l)`，结果向上取整到分。
  `r + l ≥ 100%` 时方程无解，必须拒绝保存参数并给出提示。
- 金额一律以「分」为单位的 int64 保存，费率一律以「万分比」整数保存，全程整数算术，不使用浮点。
- 底价在采购单创建与更新时按当前成本参数冻结入库，议价时只读该冻结值，不随参数变化漂移。
- 把最低售价接入 AI 议价：最终下界取「折扣最低价」与「成本底价」中较大者；跌破底价时拒绝让价并给出明确话术，不转人工。
  查不到关联采购单时底价不生效，存量商品议价行为保持零变化。
- 前端：采购台账页面与成本参数设置。

验收要点：底价计算为纯函数并有聚焦测试；议价路径有「跌破底价不让价」的回归；敏感数据不涉及。

### 3.2 第二批：手动行情搜索与选品池

目标：给预期售价提供数据参照，不把账号押进高频访问。

范围：

- 新增 `mtop.taobao.idlemtopsearch.pc.search` 端点，走 `mtop.NewClient()` 与账号级节流器，后台标记后间隔不低于 5 秒。
- 仅手动触发：一次一个关键词、一页 30 条，不自动翻页、不定时轮询。
- 遇到验证码、风控（`RGV587`/`IsRiskVerificationErr`）、会话失效或 Token 耗尽立即终止本次，不自动重试、不定时重放。
- 结果落库为行情样本，可算同关键词的成交价中位数与在售分布，用于校准预期售价；类目统计只供人工查看分布，**不参与定价**（见 §3.2.1）。
- 选品池：候选录入（粘贴文本与图片），AI 解析类目、品牌型号、成色、配件、是否包邮，输出结构化字段与置信标记。
- 四层筛选：硬过滤（类目白名单、金额上限、品牌词、需资质类目、虚拟与服务类）→ 估预期售价（同关键词行情中位数 × 成色系数，未校准要标记）→ 算最高可出价 → 看流动性（本账号同类历史成交天数）。
- 输出建议买 / 观察 / 不买，按「毛利 ÷ 压货天数」排序，每条保留计算留痕。

#### 3.2.1 校准连接键：关键词，不是类目（2026-12-22 修正）

第二批实现初期曾按「解析类目」查行情统计，实测证明该口径恒不命中且业务上错误，本批次改为按关键词校准：

- 命名空间对不上：候选类目来自 AI 对原文的自由归类，样本类目来自平台字段，SQL 是 `WHERE category=?` 精确匹配；AI 输出「数码」而平台给「手机数码>手机」时永远查不到样本。
- 粒度太粗：「手机」的在售中位数不等于某款手机的售价。用类目中位数当预期售价会产出**自信的错误价格**，再反解出错误的最高可出价，比诚实的「未校准」危险得多。

现行口径：

- 校准按关键词：关键词是样本落库时的事实（使用者亲手搜的词），天然是同类可比商品。候选解析结果只有型号非空时才推出关键词（`品牌 + 型号`、`品牌+型号`、纯型号，最多 3 个拼写）；型号为空时直接走未校准。
- 行情读取是本地查询、不产生平台请求，因此多探几个拼写没有频率代价；命中第一个有样本的关键词即停。
- 命中行情时把校准来源关键词写进警示：使用者必须知道预期售价是拿哪一次搜索的行情算出来的。
- 类目只用于展示与人工筛选：样本 `category` 仍然解析并落库，`GET /api/v1/resale/market/categories` 与 `?category=` 统计保留，但筛选不再读它们。
- 运费解析在协议层完成（`mtop` 包内，整数算术）：`MarketSearchItem.ShippingCents` 由运费文本解析，包邮强制为 0；解析不出金额时保持 0 且**不代表包邮**，是否包邮以 `FreeShipping` 为准。

边界：AI 只做结构化解析、算术与图文一致性提示；不判断真伪、不判断真实成色、不替代验货。

验收要点：新增端点必须经 `mtop.NewClient()`，禁止构造 `ClientImpl{}` 字面量或注入 `HTTPClient` 绕开节流；`TestProductionNeverInjectsHTTPClient` 必须继续通过；风控中止路径有测试；单次请求上限有测试。

### 3.3 第三批：验货门禁、上架草稿与发货单号门禁

目标：把流程串成闭环，防止货未验就上架、无单号就确认发货。

范围：

- 验货清单：拆封、配件、序列号、瑕疵照片、结论。未通过时禁止上架。
- 上架草稿：从台账一键生成，AI 写标题与描述，价格按最低售价公式填好，类目按台账类目；草稿需人工审核后发布。
- 上架前校验：必须使用自己的实拍图，不得直接复用他人图片。
- 订单新增快递单号与快递公司字段（当前完全缺失）。
- 确认发货门禁：实物订单未填真实单号时不得自动确认发货，拦下并提示人工；虚拟商品既有链路不变。
- 不改动砍价免拼与自动发货的不可变顺序。

验收要点：未验货上架被拒、无单号确认发货被拦、虚拟商品链路不受影响，三条各有回归；`AGENTS.md` 的发货顺序规则不被改写。

#### 3.3.1 第三批设计定稿（2026-12-23）

**实物订单判定（连接键）**

- 按 `orders.(cookie_id, item_id)` 反查 `resale_purchases.(listed_cookie_id, listed_item_id)`，**命中即视为实物订单**。
- 与既有 `ResalePurchases.FloorByListedItem` 使用同一连接键，`idx_resale_purchases_listed` 已是现成索引；查询为本地读，**零新增平台请求**。
- 虚拟卡密订单不可能命中任何采购单，因此虚拟链路可被测试证明零变化。
- `FloorByListedItem` 已有不带 `user` 过滤的先例；自动化执行器只有 `accountID`（cookieID）可用，沿用同一口径。

**快递单号落点**

- 在 `orders` 表新增 `tracking_no` 与 `carrier` 两列（文本，sqlite/postgres 用 `TEXT NOT NULL DEFAULT ''`，mysql 用 `VARCHAR(64) NOT NULL DEFAULT ''`）。
- 写入端点**扩展现有 `PUT /api/v1/orders/{order_id}`** 的 `OrderUpdateRequest`，不新增端点，复用既有归属校验与事务边界。
- `orders` 的每条 SELECT/Scan 路径（`Get`、`findByIDs`、`ListForUser`、`ByCookiePage`、`ByCookieCursor`、`scanOrderRows`）必须同步加列，否则会出现部分路径丢字段的静默错误。

**验货记录：追加式（append-only）**

- 验货是事实记录，重复验货只能追加新行，**覆盖会毁证据**；门禁读**最新一条**的结论。
- 未通过（结论非「通过」）时，草稿生成与草稿发布都必须被拒。

**上架草稿发布：复用既有单品发布，不新建发布路径**

- 草稿落库 → 人工审核 → 复用现有 `internal/application/items/single_publish.go`（`Service.PublishSingle` / `PublishPort`）发布，**不新增独立发布端点**，避免出现第二条 MTOP 发布路径。
- **必须走单品发布，不得走 `batch_local_publish.go`**：批量发布会自动追加 `ActionConfirmShipment`，会误建卡密自动化规则。
- 依赖方向：`internal/application/resale` **不直接 import** `internal/application/items`；在 `resale` 包内定义消费者端口 `DraftPublisher`，由 `internal/adapter` 实现适配器（adapter 允许 import 应用层包，无循环），由 `internal/composition` 负责装配。**`internal/server` 只调 `PublishDraft`，不组装发布请求、不计算指纹、不生成 `OperationID`**（见 §3.3.3 决策 G）。
- 草稿发布**必须走操作账本**：`publishSingleWithLedger` 强制 `OperationID` 与 `RequestFingerprint` 非空。草稿发布路径不得绕过账本——`OperationID` 由 adapter 生成且**必须含 `userID`**（`"resale-draft:" + userID + ":" + draftID`），因为 `single_publish_operations.operation_id` 是全局主键，不带 `userID` 会跨用户碰撞；`RequestFingerprint` 由 adapter 调用 `itemapp.FingerprintPublishRequest` 计算。
- 草稿发布是实物，必须走 `mtop` 发布请求的 `Virtual=false` 分支。

**实拍图校验**

- 草稿只接受**自己图片库**（`library_images` / `internal/application/library/`）的图片引用，**不接受外链 URL**；这是「必须使用自己的实拍图」的可测试实现。
- 发布时通过 `libraryapp.ImageService.ImageContent` 读出图片字节，填入 `PublishInput.Images`。

**AI 写标题与描述**

- 在 `internal/application/resale` 定义消费者端口 `DraftWriter`，由 `internal/adapter` 用 `resale_ai_parser.go` 的 `AIConfigReader` + `netguard.ConfiguredEndpointHTTPClient` 范式实现。
- **未配置 AI 时降级为确定性模板**（沿用 `buildResaleCandidateParser` 返回 nil 的降级先例），不得阻断服务启动。
- 硬约束：不得生成 `resaleAssertionKeywords` 里的主观断言；只能摘录采购台账的 `ConditionNote` / `Accessories` 原文；**不得判断真伪、不得判断真实成色**。

**发货门禁作用范围**

- 只拦**自动化**确认发货（`confirmShipmentWithProof`），**手动** `manualStatusShip` 不拦——路线图原文是「不得**自动**确认发货」，手动发货是使用者显式操作。
- 门禁插在账号开关读取之后、平台调用之前；被拦时发送独立的「需要人工处理」通知（见 §7）。

**本批新增 HTTP 路径**

- `POST /api/v1/resale/purchases/{purchase_id}/inspections`（追加验货记录）
- `GET /api/v1/resale/purchases/{purchase_id}/inspections`
- `POST /api/v1/resale/purchases/{purchase_id}/drafts`（生成草稿）
- `GET /api/v1/resale/drafts`、`GET /api/v1/resale/drafts/{draft_id}`
- `PUT /api/v1/resale/drafts/{draft_id}`、`DELETE /api/v1/resale/drafts/{draft_id}`
- `POST /api/v1/resale/drafts/{draft_id}/publish`

#### 3.3.2 实现决策补遗（2026-12-23，写代码前定稿）

以下六项在 §3.3.1 定稿时未覆盖，均为核实代码后补定；实现必须照此执行，不得临场改口径。

**决策 1：门禁按 `ForceConfirmShipment` 豁免**

- 手动完整发货（`manual_delivery.go` 的 `ManualFullDelivery` 与手动补发）同样进入 `confirmShipmentWithProof`，只靠 `ForceConfirmShipment: true` 绕过账号开关；完全独立的另一条手动路径是 `internal/application/orders` 的 `manualStatusShip`，它不经过执行器。
- 因此门禁必须写成 `if !task.ForceConfirmShipment { 实物判定 + 单号校验 }`，否则手动完整发货会被拦，与 §7「手动发货不受门禁约束」冲突。
- `events.go` 已明确注释 `ForceConfirmShipment` 仅供明确的人工「完整发货」使用，自动事件仍遵循账号开关，据此豁免不削弱自动门禁。

**决策 2：被拦时不改订单状态，只发独立通知**

- 被拦时**不修改订单状态**（保持 `pending_ship`），不改运行状态机：门禁返回包装 `errActionNotPerformed` 的哨兵错误，运行按既有语义记为 `failed` 且可安全重试。
- 同时在执行器内发送独立的「需要人工处理」通知（`notifyManualIntervention`），幂等键用稳定事实 `"physical-tracking:" + accountID + ":" + orderID`，禁止随机值。
- 保持 `pending_ship` 的收益：使用者补填单号后，兜底扫描会自动恢复确认发货，无需人工重放。
- 不新增订单状态值：跨三方言迁移加状态会牵动所有状态机分支，风险远大于收益。

**决策 3：通知依赖用延迟求值闭包注入执行器**

- `center.actions`（`center.go` L199）先于 `center.notifications`（L219）赋值，构造期直接取值会拿到 nil。
- 执行器新增窄闭包字段 `notifyManualIntervention func(context.Context, Task, string, string, string)`，在 `NewWithDependencies` 内注入捕获 `center` 指针的延迟求值闭包；不把 `Notifier` 接口泄漏进执行器。
- 闭包为 nil 时只拦不发通知，不得 panic（多处以空字面量构造执行器的测试依赖零值安全）。

**决策 4：实物判定直接走既有窄仓储，不新增接口**

- 执行器已持有 `store *db.Store`，且门禁位置在既有 `e.store.Cookies.GetAutoConsign` 之后，不引入新的 nil 依赖风险。
- 在 `ResalePurchases` 新增 `ExistsByListedItem(ctx, cookieID, itemID) (bool, error)`（`SELECT 1 ... LIMIT 1`，`sql.ErrNoRows` → false），执行器直接调用。这是窄仓储方法而非裸 SQL，符合 `internal/automation` 的既有范式。
- 与 `FloorByListedItem` 同样不带 `user` 过滤：执行器只有 `accountID`，沿用同一口径。

**决策 5：`PublishInput` 新增 `Virtual` 并保持既有行为不变**

- `itemapp.PublishInput` 新增 `Virtual bool`；适配器 `item_publish.go` 由硬编码 `Virtual: true` 改为透传 `input.Virtual`。
- **既有单品发布必须显式写 `Virtual: true`**（`internal/server/item_handlers.go` 的 `publishInput` 字面量），否则零值会把现有虚拟商品发布改成实物并触发「必须选择发货地」错误。批量发布 `item_batch_publish.go` 走独立路径，硬编码 `true` 不动。
- 草稿发布显式写 `Virtual: false`。

**决策 6：草稿发布必须提供完整类目，禁止回落「电子资料」**

- `mtop` 在类目未识别时会静默回落到 `DefaultVirtualPublishCategory()`（电子资料，`publish.go` L118-124 / L249-250）。对实物商品这是**错误类目**，且使用者不会收到任何提示。
- 因此草稿发布时：类目三字段（`cat_id`/`cat_name`/`channel_category_id`）必须齐全，缺一即在应用层拒绝发布，**不交给平台兜底**。
- 发货地同理：`validPublishLocation` 要求 `division_id`/`province`/`city` 非空且经纬度合法、非 (0,0)，城市文本无法构造合法发货地，必须由使用者在前端定位选择后写入草稿。第三批不做自动定位。

**指纹函数归属**

- 指纹计算必须与应用层可达：新增 `internal/application/items` 的导出函数 `FingerprintPublishRequest(PublishInput) (string, error)`，`internal/server` 的包级 `fingerprintSinglePublishRequest` 改为薄封装委托它，既有调用点零改动。
- **草稿发布的请求组装、指纹计算与 `OperationID` 生成全部在 `internal/adapter` 的 `ResaleDraftPublisher` 内完成**，`internal/server` 的 handler 只调 `DraftService.PublishDraft`。`OperationID` 固定为 `"resale-draft:" + userID + ":" + draftID`（全局主键，必须带 `userID` 才能既与单品发布不碰撞、也不跨用户碰撞）。本条与 §3.3.1 的旧口径冲突，以本条为准（见 §3.3.3 决策 G）。

**草稿表字段（落库口径）**

- 验货记录 `resale_inspections`：追加式，含结论（通过/不通过）、拆封、配件、序列号、瑕疵说明、验货图片引用（仅图片库主键）、验货时间。
- 上架草稿 `resale_drafts`：含采购单引用、上架账号、标题、描述、售价、原价、库存、运费模式与金额、发货地八字段、类目四字段、图片库主键集合、草稿状态。
- 草稿状态只有三个：`draft`（可编辑）、`published`（已上架，锁定不可编辑）、`uncertain`（远端结果不确定，永久禁止自动重放）。
- 草稿图片只存图片库主键，不存外链 URL，也不存图片字节。

#### 3.3.3 实现决策定稿（A–L，2026-12-24）

以下十二项为核实全部相关源码后的最终口径，与 §3.3.1 / §3.3.2 冲突时**以本节为准**；实现与测试都必须照此执行。

| 决策 | 口径 |
| --- | --- |
| **A 发货地落库形态** | 草稿表用单个 `location_json` 文本列；由 `internal/adapter` 用独立 payload 结构编解码，`internal/db` 不解释其内容 |
| **B AI 写稿的审计资源名** | 独立常量 `resaleAIDraftAuditResource = "resale_draft_write"` **并配独立 reader 类型**；不得复用硬编码 `resale_candidate_parse` 的 `ResaleAIConfigReader`（已有测试断言两者不等） |
| **C 指纹 canonical 形状冻结** | `FingerprintPublishRequest` 的 canonical 结构只含 `CookieID/Title/Description/PriceCents/OriginalPriceCents/Quantity/PostageMode/PostageCents/Location/Category/Images 摘要/Specs/SKUs/SpecImages`；**不得加入 `Virtual`、`UserID`、`OperationID`、`RequestFingerprint`**，否则同一请求重放会被误判为指纹不匹配 |
| **D 门禁内读订单的口径** | 读 `e.store.Orders.Get(ctx, task.OrderID)` 的 `TrackingNo`/`ItemID`/`CookieID`，**不信 `task.ItemID`**；`errors.Is(err, db.ErrNotFound)` **放行**（订单确定不存在是已知状态，不是“无法核实”）；其他读取错误、仓储缺失、采购单查询错误一律**拦下并通知**；`order.CookieID` 或 `order.ItemID` 去空白后为空、或未命中采购单（虚拟卡密）一律**放行**；命中采购单且 `TrackingNo` 空白则**拦下**。`e.store != nil` 守卫必须有 |
| **E 金额格式化** | 草稿/验货金额均非负，用 server 的 `centsDecimal`；可能为负的金额用 `resaleapp.FormatCents` |
| **F 本地收口无法与发布同事务** | 顺序固定：①读草稿 + 门禁 → ②组装 `PublishInput`（`Virtual=false`、含 `userID` 的 `OperationID`、指纹）→ ③调 `PublishSingle` → ④**成功后**才更新草稿与采购单。④失败**不是**远端不确定，返回**可重试**错误且**不得标 `uncertain`**；只有 `ErrPublishOperationUncertain` / `ErrPublishResultMissingItemID` 才置 `uncertain` |
| **G 与 §3.3.1/§3.3.2 冲突，已修正** | `DraftService.PublishDraft` 承担校验与编排；`resale` 包内定义消费者端口 `DraftPublisher`；`internal/adapter` 适配器负责读图 → 组 `PublishInput` → 算指纹 → 生成 `OperationID` → 调 `PublishSingle` → 映射三个哨兵。`internal/server` **只调 `PublishDraft`**。指纹与 `OperationID` 都在 adapter 算，`OperationID` 含 `userID` |
| **H 图片字节读取的组合根顺序** | `buildCatalogAndLibrary` 早于 `buildResaleService`，向后者传 `libraryService` 与 `catalogServices.singlePublish`，无循环依赖 |
| **I 草稿状态机** | `draft` 可编辑（PUT/DELETE 允许）；`published` 锁定；`uncertain` 锁定且**永久禁止自动重放**。生成、编辑、发布在**最新验货结论非 `pass`** 时都拒绝 |
| **J 组合根降级口径** | `buildResaleAIDraftWriter` / `buildResaleDraftPublisher` 构造失败**降级为 nil 接口**（不阻断启动）；`inspectionRepository` / `draftRepository` 缺失**必须报错**。两个降级函数必须返回**接口本身而非带类型的 nil 指针**；`buildResaleDraftPublisher` 必须在调工厂前判空 |
| **K 物流字段「未提供」语义** | 应用层 `UpdateRequest.TrackingNo` / `Carrier` 改为 `*string`：nil = 本次不涉及该列，非 nil（含指向空串）= 写入即显式清空。`Update` 改为**条件写入**（不得无条件取地址）；`normalizeOrderLogisticsFields` 改为对指针判空后裁剪 + 长度校验，并**保留 nil 请求返回校验错误**的语义。`OrderPatch.TrackingNo`/`Carrier` 本就是 `*string`（nil = 不涉及），`patchOrder` 已逐列跳过 nil，无需改。server 层 `orderUpdateRequest` / `orderUpdateRequestDTO` 同步用 `*string`，并**必须新增真实 HTTP 回归测试**证明「只改金额不清空单号」 |
| **L OpenAPI 自动覆盖的硬约束** | ①请求 schema 的**每个 property 都必须给 `example`**：自动覆盖测试会枚举**全部** properties 并用最小值填充，string 默认 `"contract-test"` 会让金额解析在 handler 阶段就 400，`example` 是唯一可控手段；②路径参数 `purchase_id` / `draft_id` 不匹配任何名称规则，自动取 `"1"`，而测试库里没有 1 号资源 → **必然 404，YAML 必须声明 404**；③每个新 operation 必须声明 handler 可能返回的**全部**状态码（`400`/`401`/`404`/`409`/`500`），未声明即 `t.Fatalf`；④响应体必须与 schema 严格一致（`ValidateResponse` 校验 required / 类型 / `nullable`），`image_ids` 与 `location` 必须做 nil 归一化 |

**错误映射（`writeResaleError`）**

| 错误 | 状态码 |
| --- | --- |
| `*resaleapp.ValidationError` | 400（用 `validation.Message`） |
| `ErrPurchaseNotFound` / `ErrInspectionNotFound` / `ErrDraftNotFound` | 404 |
| `ErrInspectionNotPassed` / `ErrDraftLocked` / `ErrDraftPublishUncertain` | 409（须在 YAML 声明） |
| `PublishDraft` 返回 `errors.New("上架发布能力未接入")` | 500 fallback |

**本批新增的 9 条 HTTP 路径**

```
GET    /api/v1/resale/purchases/{purchase_id}/inspections
GET    /api/v1/resale/purchases/{purchase_id}/inspections/latest
POST   /api/v1/resale/purchases/{purchase_id}/inspections
GET    /api/v1/resale/drafts
POST   /api/v1/resale/purchases/{purchase_id}/drafts
GET    /api/v1/resale/drafts/{draft_id}
PUT    /api/v1/resale/drafts/{draft_id}
DELETE /api/v1/resale/drafts/{draft_id}
POST   /api/v1/resale/drafts/{draft_id}/publish
```

`POST /purchases/{id}/inspections` 与 `POST /purchases/{id}/drafts` 返回 **201**；路径主键统一用 `libraryPathID`。

### 3.4 第四批：毛利核算、压货提醒与退货对账

目标：看清赚没赚，压货和退货不再靠记忆。

范围：

- 采购单关联销售单（按商品 ID 或显式关联），出毛利与净利：售价 − 买入价 − 买入运费 − 卖出运费 − 平台服务费 − 退货损耗。
- 毛利看板：按类目、按批次、按时间。
- 压货提醒：超过设定天数未售出给出降价建议或下架提醒；建议只提示，不自动改价。
- 退货对账：卖出退货与买入退款落到同一件货上，记录责任方与实际损失。

验收要点：毛利计算为纯函数并有聚焦测试；跨仓储原子操作走应用层 Unit of Work，handler 不直接 `BeginTx`。

## 4. 每个批次必须满足的固定约束

以下来自 `AGENTS.md`、`docs/architecture/dependency-rules.md`、`docs/architecture/comment-standard.md`，每批都适用，不逐批复述。

### 4.1 架构

- 六阶段已完成，全部门禁永久生效；不得新增白名单、baseline、忽略路径或 warning-only 旁路。
- `internal/server` 只做 HTTP/SPA transport：不得新增直接 `Store.DB`、事务、MTOP、浏览器、凭证续期、业务 worker 或平台会话逻辑。
- 新用例走应用服务；应用服务不依赖 `net/http`、chi 或前端兼容字段。
- `internal/db` 拥有 SQL、方言、迁移与仓储实现，不导入上层。
- `internal/xianyu`、`internal/browser` 不写业务数据、不决定自动化规则。
- 接口由消费者定义且最小；禁止 service locator、万能 repository、运行时 setter 回填必需依赖。
- 新 handler 不得直接调用 `BeginTx`；跨仓储原子操作走应用层 Unit of Work。

### 4.2 HTTP 契约

- 新接口用 `/api/v1` 前缀。
- 请求与响应用具名 DTO，禁止匿名 handler 请求结构、动态 `map[string]any` 响应契约、直接序列化 DB 模型。
- 失败用统一错误 envelope 与正确状态码；禁止 HTTP 200 + `success:false`；禁止新增 `detail`/`msg`/`error` 别名。
- `api/openapi.yaml` 是 `/api/v1/**` 与 `/health` 的唯一契约源；每个新 operation 必须更新规范、重新生成 `frontend/shared/api-contract/generated/schema.ts`、加真实 handler 契约测试。
- 生成类型只读；feature UI model 留在自己的 API adapter 后面。

### 4.3 数据库

- 每个迁移保持 SQLite、MySQL、PostgreSQL 编号与最终 schema 对齐。
- 当前最新迁移为 `00068`（订单快递单号、验货记录、上架草稿），新迁移从 `00069` 起。
- 不向上层暴露新的裸 `*sql.DB`；加窄仓储方法或显式 Unit of Work。
- SQL 行结构、持久化模型、领域模型、HTTP DTO 不得合并成一个便利类型。
- 数据库行为变更需 SQLite 聚焦测试，可用时补 MySQL/PostgreSQL 回归或 `cmd/dbverify` 证据。

### 4.4 敏感数据

- 账号摘要与所有权检查不得读取或解密 Cookie、Token、密码或加密 metadata。
- 敏感持久化模型不得序列化为 HTTP 响应或前端状态。
- 日志、通知、API 错误、测试失败输出不得含明文凭证。
- 所有权检查返回存在性或非敏感身份，不返回解密后的 Cookie 映射。
- 不在持凭证锁期间执行慢外部 I/O。

### 4.5 中文注释

- 适用于 Go、TypeScript、TSX 的生产与测试代码。
- 每个新增或修改的函数、方法、匿名函数、参数、返回值、包级变量、常量、字段、局部变量、短声明、循环变量、回调参数、React state、setter、ref、memo 值都要有准确中文注释。
- 注释必须解释业务含义、输入输出语义、单位、生命周期、所有权、取消、并发、敏感性或兼容约束，不能翻译标识符或复述语法。
- 行为或所有权变化时同步更新注释；material 改动的文件要清掉对应历史 baseline 条目。
- 生成代码、第三方代码、`internal/webui/static` 不在手工注释范围。
- 门禁：`make comments`（Go）与 `npm --prefix frontend run comments:check`（前端）。

### 4.6 前端

- 新代码遵循 `app -> features -> shared`；feature 不得导入另一 feature 的内部文件，shared 不得导入 feature。
- 组件不得直接调用 `fetch` 或 `axios`；走 shared HTTP client 与 feature API adapter。
- 不把可派生值存进 state；用户触发的副作用放事件处理器；依赖不同的 effect 拆开；依赖前值的更新用函数式写法。
- 每个异步 effect 或请求都要有取消或最新代次行为，防止晚到响应覆盖当前状态；独立请求并行发起。
- 不为没有具体理由的加 memo；不在父组件内定义子组件。
- 服务端数据、表单状态、短暂 UI 状态分开；重页面按路由或 feature 懒加载。
- 新增或实质改动的用户流程要有成功、失败、取消、切换、晚到响应的行为测试。

### 4.7 生命周期与并发

- 后台 goroutine 必须写明 owner、Context 来源、取消路径与 Wait/Join 路径。
- Start 不得让部分构造的对象可观察；Stop/Close 在契约允许时幂等。
- channel 由发送方关闭，除非有更具体的书面所有权规则。
- 不得持互斥锁执行不可控的网络、浏览器或用户等待 I/O。
- 有并发使用的类型要写明哪把锁保护哪些字段以及允许的锁顺序。

### 4.8 平台请求与冻结项

- 所有 MTOP 出站请求经过 `internal/xianyu/mtop/pacer.go` 的账号级节拍器（同账号请求起点间隔不低于 2 秒加随机抖动，后台标记后不低于 5 秒）。
- 生产代码只能通过 `mtop.NewClient()` 获取客户端；禁止在 `mtop` 包外构造 `ClientImpl{}` 字面量或注入 `HTTPClient` 绕开节流（`pacer_test.go` 的 `TestProductionNeverInjectsHTTPClient` 扫描 `internal` 与 `cmd` 守护）。
- 一次用户操作或一次调度扫描最多对应一次（或极少量、有上限的）平台请求；禁止列表 × 每项一次的扇出。
- 批量循环遇风控、会话过期或 Token 耗尽立即终止本批，不请求其余项，不依赖定时冷却自动重放。
- 新增会调用 MTOP 的循环、定时器、并发 worker 或前端自动触发请求，必须在设计中写明单次请求上限、是否标记后台节流、遇风控如何中止，并补对应测试。
- 冻结滑块文件不碰：`internal/browser/slider.go`、`slider_test.go`、`token_captcha.go`、`token_captcha_test.go`、`token_captcha_fallback.go`、`token_captcha_fallback_integration_test.go`、`token_captcha_orchestrator_test.go`。
- 不改写砍价免拼与自动发货的不可变顺序。

### 4.9 覆盖率

- 每个新增或修改的确定性函数、分支与错误路径都要有聚焦测试；优先注入依赖、本地 `httptest`、内存数据库、本地 Playwright 页面，避免真实平台调用。
- `make cover`（普通 Go 基线）、`make cover-browser`（Chromium 可用时）、`make cover-frontend`（React/Vite V8 报告）。
- 覆盖率报告是验证产物，不得提交（`cover*.out` 与 `frontend/coverage/` 保持生成物）。
- 不得排除生产业务文件、降低阈值、把业务代码标记忽略或弱化断言来提高百分比。
- 测试只能跳过真正需要真实账号、私有平台状态或不可用外部服务的行为。
- 覆盖率声明必须包含命令、是否使用 `RUN_BROWSER_INTEGRATION=1`、Go 与前端语句百分比，以及真实账号/外部平台例外。

## 5. 每批验收命令

每批在完成时至少执行：

```text
make check          # fmt + architecture + api-check + vet + lint + test + comments
make cover
make cover-frontend
make frontend
make smoke
git diff --check
```

涉及 MTOP 或自动化时加：

```text
make test-server-race
```

涉及数据库迁移时，可用时加：

```text
TEST_MYSQL_URL=... TEST_POSTGRES_URL=... go test ./internal/db -run TestMultiDB -v
```

失败时批次状态保持不变，修复后重跑完整命令；只有全部成功才更新本文件的状态表并创建该批次的最终中文提交。不得为了让门禁通过而扩大白名单、baseline、忽略路径或降级为告警。

## 6. 批次状态

| 批次 | 状态 | 最终提交 | 证据 |
| --- | --- | --- | --- |
| 第一批 采购台账与成本底价 | 已完成 | 第一批：采购台账与成本底价 | 见 §6.1 |
| 第二批 手动行情搜索与选品池 | 已完成 | 第二批：手动行情搜索与选品池 | 见 §6.2 |
| 第三批 验货门禁、上架草稿与发货单号门禁 | 已完成 | 第三批：验货门禁、上架草稿与发货单号门禁 | 见 §6.3 |
| 第四批 毛利核算、压货提醒与退货对账 | 未开始 | — | — |

状态只能由「未开始」变为「已完成」，且必须同时写入最终提交与验证证据。不得标记部分完成。

「最终提交」列写提交标题而非哈希：提交无法在自身内容中写入自身哈希，与 `refactoring-master-plan.md`、`refactoring-progress.md` 的「最终提交绑定：<标题>」惯例一致。

### 6.1 第一批验证证据（2026-12-22 实测）

以下命令全部在 macOS arm64、`go1.26.4`、`node v24.11.1` 上实际执行并通过。

| 命令 | 结果 |
| --- | --- |
| `make check` | 全绿：fmt、architecture、api-check、docs-check、vet、golangci-lint 0 issues、`go test ./...` 全部 ok、commentlint（Go + 前端）双通过 |
| `make cover` | 通过；Go 语句总覆盖率 90.1%；`internal/application/resale` 98.4% |
| `make cover-frontend` | 通过；141 文件 / 880 测试；语句 93.23%、分支 79.44%、函数 93.48%、行 95.91%；`app/features/resale` 96.41% / 80.9% / 100% / 97.28% |
| `make frontend` | 通过；`ResaleLedger` chunk 23.54 kB |
| `make smoke` | 通过（真实二进制启动、健康检查、初始化、登录、核心列表、前端首页、优雅退出） |
| `make test-server-race` | 通过；`ok xianyu-go/internal/server 5.755s` |
| `git diff --check` | 无空白错误（工作区与暂存区均 exit=0） |

覆盖率声明：Go 语句 90.1%（`make cover`，未使用 `RUN_BROWSER_INTEGRATION=1`），前端语句 93.23%（`make cover-frontend`）。真实账号/外部平台例外：第一批**零新增平台请求**，不涉及 MTOP、Chromium 页面或真实账号路径，因此不存在需跳过的外部依赖行为。

`make cover-browser`（使用 `RUN_BROWSER_INTEGRATION=1`）在本机**未通过**，且经基线核实属于既有环境性失败，与第一批无关：

- 失败用例为冻结滑块集成测试 `TestReferencePlaywrightSliderBrowserIntegration`，断言为 `duration_ms=1916` / `1552` 超过上限 `1300`；`moves`、`vertical_span`、`overshoot` 三项均合规，日志显示滑块本身验证成功。
- `internal/browser` 及其全部依赖包（`logsafe`、`logging`、`orderspec`、`xianyu`、`xianyu/protocol`、`xianyu/mtop`、`xianyu/cookierefresh`）在本批次**零改动**，与 `origin/main` 逐字节相同。
- 在 `origin/main`（`258825fd`）的独立只读 worktree 上复现同一失败（`duration_ms=1552`）。
- 失败文件 `internal/browser/token_captcha_fallback_integration_test.go` 属 `docs/slider-captcha-frozen-spec.md` 冻结范围，**本批次不得修改**；第一批零平台请求、不涉及浏览器路径，该失败不影响第一批验收。

### 6.2 第二批验证证据（2026-12-23 实测）

以下命令全部在 macOS arm64、`go1.26.4`、`node v24.24.0` 上实际执行并通过。

| 命令 | 结果 |
| --- | --- |
| `make check` | 全绿：fmt、architecture、api-check、docs-check、vet、golangci-lint 0 issues、`go test ./...` 全部 ok、commentlint（Go + 前端）双通过 |
| `make cover` | 通过；Go 语句总覆盖率 90.2%；`internal/application/resale` 99.1%、`internal/server` 96.5%、`internal/xianyu/mtop` 92.7%、`internal/adapter` 92.1%、`internal/db` 91.4% |
| `make cover-frontend` | 通过；143 文件 / 941 测试；语句 93.44%、分支 79.65%、函数 93.74%、行 96.03%；`app/features/resale` 的 `api.ts` 100% / 93.54% / 100% / 100%、`hooks.ts` 97.32% / 77.7% / 100% / 97.8%、`format.ts` 98.3% / 98.21% / 100% / 100% |
| `make smoke` | 通过（真实二进制启动、健康检查、初始化、登录、核心列表、前端首页、优雅退出） |
| `make test-server-race` | 通过；`ok xianyu-go/internal/server 5.623s` |
| `go test ./internal/db -run TestMultiDB_TargetMatrix -v` | 通过；sqlite PASS，mysql 与 postgres 因未配置 `TEST_MYSQL_URL` / `TEST_POSTGRES_URL` 而 SKIP |
| `git diff --check` | 无空白错误（exit=0） |

覆盖率声明：Go 语句 90.2%（`make cover`，未使用 `RUN_BROWSER_INTEGRATION=1`），前端语句 93.44%（`make cover-frontend`）。真实账号/外部平台例外：本批次新增的行情搜索全部走注入的平台替身完成，**零真实平台请求**；协议层令牌轮换、官方令牌刷新、风控中止与会话失效分支均以内存传输与本地 `httptest` 服务覆盖，不需要真实账号或私有平台状态。

本批次新增生产代码的聚焦补测（本轮完成）：

- `internal/xianyu/mtop/market_search_transport_test.go`（新增）：覆盖上下文 Cookie 会话优先、令牌轮换后重试间隔被取消、官方令牌刷新失败、刷新后重试间隔被取消、令牌重试耗尽、空端点回落官方地址、端点无法解析、传输层失败、响应体读取失败、非 2xx 分类与超大热度值共 11 个用例。
- `internal/server/resale_dto_normalization_test.go`（新增）：覆盖解析结果与筛选结论两个 DTO 转换函数的 nil 集合归一化与原值保留。
- `internal/server/resale_handlers_error_mapping_test.go`（新增）：覆盖 11 个转卖 Handler 的缺会话 401、路径主键非法与请求体损坏与必填关键词缺失的 400、5 个只读端点在数据库不可用时的 500，以及解析结果损坏时列表整体失败且不回显原文。

补测后 `resale_candidate_dto.go`、`resale_candidate_handlers.go`、`resale_market_handlers.go`、`resale_market_dto.go` 全部函数 100%，`market_search.go` 除 §7 列出的三处判定不可达分支外全部覆盖。

`make cover-browser`（使用 `RUN_BROWSER_INTEGRATION=1`）本轮**未重跑**：§6.1 记录的既有环境性失败仍在（冻结滑块集成测试 `TestReferencePlaywrightSliderBrowserIntegration` 的 `duration_ms` 超过上限 1300），且本批次 `internal/browser` 零改动。

### 6.3 第三批验证证据（2026-12-24 实测）

以下命令全部在 macOS arm64、`go1.26.4`、`node v24.24.0` 上实际执行并通过。

| 命令 | 结果 |
| --- | --- |
| `npm --prefix frontend run typecheck` | 通过；`tsc --noEmit` 零报错 |
| `make frontend` | 通过；`ResaleInspections` chunk 10.04 KiB、`ResaleDrafts` chunk 20.64 KiB、`ResaleLocationPicker` chunk 0.40 KiB |
| `npm --prefix frontend run test` | 通过；145 文件 / 1042 测试 |
| `make check` | 全绿：fmt、architecture、api-check、docs-check、vet、golangci-lint 0 issues、`go test ./...` 全部 ok、commentlint（Go + 前端）双通过 |
| `make cover` | 通过；Go 语句总覆盖率 90.3%；`internal/application/resale` 99.0%、`internal/application/orders` 99.8%、`internal/application/items` 97.2%、`internal/automation` 97.9%、`internal/server` 96.5%、`internal/adapter` 92.0%、`internal/db` 91.4%、`internal/composition` 79.6% |
| `make cover-frontend` | 通过；145 文件 / 1042 测试；语句 93.67%、分支 79.77%、函数 93.97%、行 96.13%；`app/features/resale` 98.29% / 83.69% / 100% / 98.4% |
| `make smoke` | 通过（真实二进制启动、健康检查、初始化、登录、核心列表、前端首页、优雅退出） |
| `make test-server-race` | 通过；`ok xianyu-go/internal/server` |
| `go test ./internal/db -run TestMultiDB_TargetMatrix -v` | 通过；sqlite PASS，mysql 与 postgres 因未配置 `TEST_MYSQL_URL` / `TEST_POSTGRES_URL` 而 SKIP（本机无 Docker/OrbStack，**只有 SQLite 证据，不得宣称 mysql/postgres 实测通过**） |
| `git diff --check` | 无空白错误（exit=0） |

覆盖率声明：Go 语句 90.3%（`make cover`，未使用 `RUN_BROWSER_INTEGRATION=1`），前端语句 93.67%（`make cover-frontend`）。真实账号/外部平台例外：本批次新增的草稿发布、类目推荐与 AI 写稿全部走注入的平台替身与本地 `httptest` 服务完成，**零真实平台请求**；发货单号门禁只读本地订单与采购单事实，不产生任何 MTOP 请求。唯一未实测项是真实账号下的草稿上架发布（需真实平台返回 `item_id`），已由 `stubPublishMTop` 替身覆盖成功、不确定与缺 `item_id` 三条分支。

本批次新增生产代码的聚焦补测（本轮完成）：

- `internal/automation/physical_shipment_gate_test.go`（新增）：覆盖未登记单号拦下、已登记放行、虚拟卡密订单零变化、任务快照过期标识不得绕过、订单不存在放行、订单读取失败拦下、**采购单查询失败拦下**、缺账号或商品标识放行、人工完整发货绕过、幂等键稳定、仓储缺失拦下、空白单号视为未登记共 12 个用例；门禁三个函数全部 100%。
- `internal/application/resale/inspections_test.go`、`drafts_error_paths_test.go`（新增）：覆盖验货追加式写入、最新结论读取、生成/编辑/发布在结论非 `pass` 时全部拒绝、草稿锁定与 `uncertain` 禁止自动重放、字段校验顺序与发货地/实拍图/类目三项硬约束。
- `internal/adapter/resale_draft_publisher_test.go`、`resale_draft_repository_test.go`、`resale_inspection_repository_test.go`、`resale_ai_draft_writer_test.go`、`resale_ai_draft_config_test.go`（新增）：覆盖发布输入组装、指纹与含 `userID` 的 `OperationID`、三个哨兵错误映射、`location_json` 编解码、AI 写稿降级与主观断言拦截、独立审计资源名。
- `internal/application/items/publish_fingerprint_test.go`、`internal/adapter/item_publish_virtual_test.go`（新增）：覆盖 canonical 形状冻结（不含 `Virtual`/`UserID`/`OperationID`）与 `Virtual` 透传。
- `internal/server/order_logistics_http_test.go`、`internal/adapter/order_logistics_fields_test.go`、`internal/application/orders/update_service_logistics_test.go`（新增）：真实 HTTP 回归证明「只改金额不清空已填单号」，以及 nil = 不涉及 / 非 nil 空串 = 显式清空的指针语义。
- `internal/server/resale_inspection_draft_contract_test.go`、`resale_draft_dto_test.go`、`resale_inspection_dto_test.go`、`resale_handlers_error_mapping_test.go`（新增）：覆盖 9 条新路径的 OpenAPI 契约一致性、DTO nil 归一化与错误状态码映射。
- `internal/db/resale_inspection_drafts_test.go`（新增）：覆盖三方言 `00068` 迁移后的验货与草稿读写。
- 前端 `ResaleDrafts.test.tsx`（31 测试）、`ResaleInspections.test.tsx`（16 测试）、`orderActions.test.tsx`（新增物流字段保留/清空/省略三态用例）：覆盖门禁读数五态、晚到旧响应不覆盖、14 条草稿校验按序拦截、类目推荐在飞期间禁用、发布/删除确认取消与失败不重放、路由与侧栏同步守卫、页面 chunk 预算。

补测后 `internal/automation/physical_shipment_gate.go`、`internal/application/resale/inspections.go`、`internal/application/resale/drafts.go`（除 §7 列出的判定不可达分支外）、`internal/application/items/publish_fingerprint.go`、`internal/application/orders/update_service.go` 全部函数达到 100% 或仅剩环境性分支。

架构门禁处置：本批新增发货单号门禁使 `internal/automation/action_executor.go` 达 863 行、超过阶段六质量门禁的 800 行上限。门禁是独立业务职责，已按「必须按业务职责拆分」的要求拆到 `internal/automation/physical_shipment_gate.go`（88 行），`action_executor.go` 回落到 785 行。**未新增任何白名单、baseline 或忽略路径**；门禁调用点仍在 `confirmShipmentWithProof`（账号开关之后、`confirmShipmentAttempt` 之前），位置与语义均未改变。

`make cover-browser`（使用 `RUN_BROWSER_INTEGRATION=1`）本轮**未重跑**：§6.1 记录的既有环境性失败仍在（冻结滑块集成测试 `TestReferencePlaywrightSliderBrowserIntegration` 的 `duration_ms` 超过上限 1300），且本批次 `internal/browser` 零改动（`git status -- internal/browser` 为空）。

## 7. 遗留与风险

| 项 | 说明 |
| --- | --- |
| 全站搜索是买家侧接口 | 用卖家凭证调用属于身份错位，平台发现即风控；因此只做手动、单页、不轮询 |
| 闲鱼无卖家开放平台 | 本仓库走网页端非公开接口，未获官方授权，账号可能被封；封号成本由使用者承担 |
| 选品仍需人工发现 | 无全站商品列表接口，候选来源是使用者逛到后粘贴，或会话内商品查询 |
| 验货无法自动化 | 图片判断不了屏幕坏点、电池衰减、拆修史；验货清单只能卡流程，不能替代人 |
| 物流成本未实测 | 卖出运费与服务费率需使用者按实际类目填写，系统不内置费率 |
| 预期售价依赖历史成交 | 无同关键词行情时标记「未校准」，不使用类目行情顶替（见 §3.2.1） |
| 平台类目字段未实测 | 样本 `category` 的平台字段名（`categoryName`/`catName`/`category` 等）目前是推断，需真实账号抓包核实；该字段只影响展示与人工筛选，不影响定价校准 |
| 平台运费字段未实测 | 运费文本形态（`freight`/`shippingFee` 等）同样是推断；解析不出金额时运费保持 0 且不当作包邮，需人工核对 |
| 流动性恒为未知 | 第二批没有同类历史成交数据源，`ScreenCandidate` 一律传零值 `LiquidityStats`，所有候选都走「流动性未知」路径；数据源要到第四批才能补齐 |
| 判定不可达的分支 | `market_search.go` L189-191（`json.Marshal` 失败：载荷只含 `string`/`int`/`map[string]any{string}`，不可能序列化失败）、L468-470 与 L478-480（`strconv.ParseInt` 失败：前者有 `marketDigitsOnly` 与 12 位上限前置守卫，后者 `padded` 不超过 2 位）、`application/resale/market.go` L140 与 L268（默认 clock 闭包，仅生产构造路径，测试一律注入 `service.now`）；以上五处不做无意义测试 |
| 卖出端周转未解决 | 收得再便宜，卖不出去就是库存；压货提醒只提示，不自动改价 |
| 实物发货接口未验证 | 本仓库唯一的确认发货端点是 `mtop.taobao.idle.logistic.consign.dummy`，载荷硬编码 `NewUnconsign: true`（无需邮寄发货），无分支可改为实物物流。第三方线索（均未验证）指向 `mtop.taobao.idle.logistics.merchant.consign.dummy`（注意 `logistics` 复数）与 `logistics.merchant.consign.page.render`（参数名 `tradeId`）。第三批**不实现**真实物流接口，门禁语义仅为「实物订单未填真实单号时，不得调用虚拟发货接口自动确认发货」，拦下并提示人工去平台填单号发货。**不得宣称支持实物自动发货** |
| 手动发货不受门禁约束 | 发货单号门禁只拦自动化确认发货（`confirmShipmentWithProof`），手动 `manualStatusShip` 是使用者显式操作，不拦。这是「不得**自动**确认发货」字面语义的直接结果，使用者需自行保证手动发货前已填单号 |
| 草稿发布的本地收口不可事务化 | 远端发布与本地草稿/采购单回写无法放进同一事务（决策 F）。远端已成功而本地回写失败时返回**可重试**错误，使用者重新点发布即可；只有远端结果不确定（`ErrPublishOperationUncertain` / `ErrPublishResultMissingItemID`）才置 `uncertain` 并永久禁止自动重放。存在「远端已上架但本地仍为 `draft`」的窗口，需使用者到平台核对 |
| 订单物流字段「未提供」语义 | `UpdateRequest.TrackingNo` / `Carrier` 为 `*string`（决策 K）：nil = 不涉及，非 nil = 写入（含指向空串的显式清空）。**修复前的 BUG**：两列在应用层被无条件取地址写入，而 server 的 `orderUpdateRequest` 与 `orderHTTPAdapter.Update` 都没有映射这两个字段，导致**任何经过 HTTP 的订单更新都会静默清空已填单号**。本批修复并补真实 HTTP 回归测试 |
