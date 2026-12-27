// 本文件实现闲鱼 PC 编辑页的「读取可编辑详情」与「受控在售改价」两个 MTOP 端点。
//
// 频率约束：一次 EditItemPrice 恰好发起「读快照 → 写编辑 → 回读确认」三次平台请求，
// 无循环、无并发、无批量、无定时重放；只有签名令牌过期才按同批次下架端点的上限恢复重试，
// 风控、会话失效与平台失败立即返回，调用方必须按「无法证明是否已执行」处理并永久禁止自动重放。
// 契约依据：docs/architecture/resale-roadmap.md §8.2.1（2026-12-26 实物类目在售单规格商品实测）。
package mtop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"xianyu-go/internal/xianyu/protocol"
)

const (
	// ItemEditDetailAPI 是读取在售商品可编辑详情的 MTOP 端点。
	ItemEditDetailAPI = "https://h5api.m.goofish.com/h5/mtop.idle.pc.idleitem.editDetail/1.0/"
	// ItemEditPriceAPI 是提交在售商品修改的 MTOP 端点；它带发布语义，对已下架商品提交会把它重新上架。
	ItemEditPriceAPI = "https://h5api.m.goofish.com/h5/mtop.idle.pc.idleitem.edit/1.0/"
)

const (
	// itemEditDetailAPIName 是读取端点在 MTOP 网关注册的接口名，作为查询参数 api 的取值。
	itemEditDetailAPIName = "mtop.idle.pc.idleitem.editDetail"
	// itemEditPriceAPIName 是写入端点在 MTOP 网关注册的接口名，作为查询参数 api 的取值。
	itemEditPriceAPIName = "mtop.idle.pc.idleitem.edit"
	// itemEditVersion 是两个端点的接口版本；端点路径段与查询参数 v 必须与它保持一致。
	itemEditVersion = "1.0"
	// itemEditPublishPagePrefix 是 PC 编辑页地址前缀；Referer 必须是编辑页，Origin 必须由它推导。
	itemEditPublishPagePrefix = "https://www.goofish.com/publish?itemId="
	// itemEditDetailSPM 是读取请求的来源位点参数，同时写入 spm_cnt 与 spm_pre。
	itemEditDetailSPM = "a21ybx.item.0.0"
	// itemEditPriceSPM 是写入请求的来源位点参数，同时写入 spm_cnt 与 spm_pre。
	itemEditPriceSPM = "a21ybx.publish.0.0"
	// itemEditDetailLogID 是读取请求的日志追踪参数，用于在平台侧区分该接口的调用来源。
	itemEditDetailLogID = "xianyu_item_edit_detail"
	// itemEditPriceLogID 是写入请求的日志追踪参数，用于在平台侧区分该接口的调用来源。
	itemEditPriceLogID = "xianyu_item_edit"
	// itemEditTimeout 是单次往返超时，与同批次下架端点保持同一取值。
	itemEditTimeout = 25 * time.Second
	// itemEditOnSaleStatus 是 editDetail 返回的在售状态取值；已下架为 "1"。
	itemEditOnSaleStatus = "0"
	// itemEditBizCode 是写入请求固定携带的发布业务码与发布场景。
	itemEditBizCode = "pcMainPublish"
	// itemEditPhysicalItemTypeStr 是实测确认的实物商品类型取值，同时用作快照缺失 itemTypeStr 时的补值。
	itemEditPhysicalItemTypeStr = "b"
)

// ErrItemEditRejected 表示平台在成功返回码下明确声明本次编辑未生效，商品价格未变。
// 它与「无法证明平台是否已执行」必须严格区分：前者允许使用者修正条件后再次尝试，
// 后者必须由调用方标记为不确定并永久禁止自动重放。
// 触发判据未在真实账号实测：只有平台给出布尔型 data.success=false 时才认定拒绝，其余一律按写成功处理并交由回读确认。
var ErrItemEditRejected = errors.New("平台明确拒绝改价请求，商品价格未变")

// ErrItemEditNotSent 表示改价写请求确定没有发出，商品价格未被本次调用改动，可以再次尝试。
// 它只出现在参数无效、签名令牌始终缺失、快照闸门拒绝与载荷构造失败这几类零写请求路径上；
// 任何已发出写请求的失败都不带这个标记，调用方必须按「无法证明是否已执行」处理。
// 读快照请求本身不改动挂牌，因此闸门拒绝仍带本标记。
var ErrItemEditNotSent = errors.New("商品改价请求未发出")

// ErrItemEditVirtualCategory 表示无法确认商品属于实物类目，改价在本地被拒绝。
// 本仓库唯一实测通过的样本是实物类目，虚拟类目改价没有任何实测证据，
// 外部线索指向虚拟类目可能被 FAIL_BIZ_PC_NOT_SUPPORT_PUBLISH_OR_EDIT 拦下，因此必须拒绝而不是试探。
var ErrItemEditVirtualCategory = errors.New("无法确认为实物类目，拒绝在售改价")

// ErrItemEditMultiSKU 表示商品是多规格商品，改价在本地被拒绝。
// 多规格改价的请求形态未实测，逐行改写 SKU 价格存在部分改写损坏挂牌的风险。
var ErrItemEditMultiSKU = errors.New("多规格商品拒绝在售改价")

// ErrItemEditNotOnSale 表示商品当前不是在售状态，改价在本地被拒绝。
// 编辑请求带发布语义，对已下架商品提交会把它重新上架，因此非在售一律不得发出写请求。
var ErrItemEditNotOnSale = errors.New("商品当前不是在售状态，拒绝在售改价")

// ErrItemEditNotDecrease 表示平台当前售价不高于改价目标，本链路只做降价，改价在本地被拒绝。
//
// 为什么这道闸门必须在平台层：本仓库唯一持有「写请求发出前」平台快照的地方就是这里。
// 调用方的本地记录可能已经漂移（例如平台售价被手动改低），把「只降不涨」放在调用方判定，
// 就只能等写请求成功之后才发现方向错误——此时涨价已经真实发生，而本链路不做自动回滚。
// 因此本端点把语义收紧为「只降不涨」：目标价必须严格低于平台快照售价，
// 等于（无意义写入）或高于（涨价）都在写请求发出之前本地拒绝，平台零写请求。
var ErrItemEditNotDecrease = errors.New("平台当前售价不高于改价目标，拒绝在售改价")

// ItemEditGateError 是四道快照闸门拒绝改价时带上来的平台事实。
//
// 为什么必须是类型化错误而不是只靠哨兵：闸门拒绝时平台快照里的售价其实已经读到了，
// 而调用方仍然需要它才能在审计里如实记录「改价前平台实际售价」。
// 零写请求路径原本只返回哨兵，调用方拿不到任何价格事实，只能把审计价格记成 0，
// 让「平台快照售价是多少」这一条已确认的事实白白丢失。
//
// 字段边界不可放宽：SafeDetail 只允许放本文件内的固定常量文本，绝不允许放平台返回的字段原值
// （例如在售状态文本 itemStatus），因为它会随错误链传到传输层并被回显给使用者。
// Reason 只用于诊断与日志，同样禁止回显给使用者。
type ItemEditGateError struct {
	// BeforePriceCents 是写请求发出前平台快照里的实际售价，单位为分。
	// 它是本次链路唯一可信的价格事实：闸门拦下时写请求未发出，因此它就是改价前平台实际售价。
	BeforePriceCents int64
	// Reason 是闸门拒绝的完整诊断文本，可含平台字段原值；只进错误链与日志，禁止回显给使用者。
	Reason string
	// SafeDetail 是可安全对外展示的补充说明，只允许本文件内的固定常量文本；无补充说明时为空串。
	SafeDetail string
}

// Error 返回含具体闸门原因的诊断文本。
// 文本可能包含平台字段原值，因此只能用于诊断与日志，传输层必须按闸门类型渲染固定文案而不是原样回显。
func (e *ItemEditGateError) Error() string {
	return fmt.Sprintf("改价在本地闸门被拒绝：%s", e.Reason)
}

// ItemEditDetail 是 editDetail 快照的最小安全视图，附带构造写载荷所需的全量原始快照。
type ItemEditDetail struct {
	// ItemID 是平台商品标识；快照未给出时退回调用方请求的标识。
	ItemID string
	// ItemStatus 是平台原样状态文本；"0" 为在售，"1" 为已下架。
	ItemStatus string
	// PriceCents 是当前售价，单位为分，由 itemPriceDTO.priceInCent 解析而来。
	PriceCents int64
	// Quantity 是库存数量；快照未给出可解析值时为 0，本链路不据此做任何判定。
	Quantity int64
	// HasSKU 表示商品是否多规格，即 itemSkuList 非空。
	HasSKU bool
	// IsVirtual 表示是否按虚拟类目处理；无法确认为实物类目时即为 true。
	IsVirtual bool
	// VirtualReason 给出无法确认为实物类目的具体原因；已确认实物时为空串。
	// 它让调用方能区分「平台规则拒绝」与「本仓库证据不足」，从而给出不同的人工处理建议。
	VirtualReason string
	// Snapshot 是全量原始快照，只允许用于构造写载荷，禁止写入日志、错误或任何响应。
	Snapshot map[string]any
}

// String 返回不含快照内容的安全摘要，避免误把 Snapshot 打进日志或错误文本。
func (d ItemEditDetail) String() string {
	return fmt.Sprintf("ItemEditDetail{ItemID=%s ItemStatus=%s PriceCents=%d Quantity=%d HasSKU=%t IsVirtual=%t VirtualReason=%q}",
		d.ItemID, d.ItemStatus, d.PriceCents, d.Quantity, d.HasSKU, d.IsVirtual, d.VirtualReason)
}

// ItemEditPriceResult 是改价成功的结果。
type ItemEditPriceResult struct {
	// UpdatedCookies 是合并响应 Set-Cookie 后的凭证；只能由适配器持久化，禁止日志或序列化输出。
	UpdatedCookies string
	// BeforePriceCents 是写请求发出前平台快照里的实际售价，单位为分。
	// 它是调用方核对「本次确实是降价」的唯一权威依据：调用方手里的本地价格可能已经漂移，
	// 不能用它判断方向。缺少这个值会让调用方无法区分「降价成功」与「价格漂移」。
	BeforePriceCents int64
	// AppliedPriceCents 是回读确认后平台实际生效的售价，单位为分；回读失败时填入本次写入的目标值。
	AppliedPriceCents int64
}

// ItemEditDetailer 是读取在售商品可编辑详情的能力。
type ItemEditDetailer interface {
	// EditItemDetail 读取一件商品的可编辑详情快照；cookiesStr 只用于本次请求，禁止写入日志、错误或响应。
	EditItemDetail(ctx context.Context, cookiesStr, itemID string) (*ItemEditDetail, error)
}

// ItemEditPricer 是降低在售商品价格的能力。
// 实现方对一次调用必须恰好发起「读快照 → 写编辑 → 回读确认」三次平台请求，无循环、无并发、无批量、无定时重放。
type ItemEditPricer interface {
	// EditItemPrice 把一件在售商品降价到目标售价（单位：分）并回读确认平台实际生效值。
	// 目标售价必须严格低于平台快照售价，否则在本地拒绝且零写请求（见 ErrItemEditNotDecrease）。
	EditItemPrice(ctx context.Context, cookiesStr, itemID string, newPriceCents int64) (*ItemEditPriceResult, error)
}

// 编译期保证 *ClientImpl 同时实现读取与改价两项能力。
var (
	_ ItemEditDetailer = (*ClientImpl)(nil)
	_ ItemEditPricer   = (*ClientImpl)(nil)
)

// itemEditVirtualCategoryKeywords 是类目名中一旦命中就按虚拟或服务类处理的关键词表。
//
// 判定只扫描平台给出的类目名，不扫描标题与描述：类目是平台自己的分类结论，
// 标题与描述的关键词筛选属于应用层（internal/application/resale/screening.go）的职责，平台层不重复实现。
var itemEditVirtualCategoryKeywords = []string{
	"虚拟", "卡密", "点卡", "账号", "游戏", "代练", "充值", "会员", "激活码", "兑换码", "序列号",
	"CDK", "课程", "教程", "培训", "网课", "资料", "电子书", "软件", "授权", "订阅", "租赁",
	"礼券", "优惠券", "兑换券", "皮肤", "装备", "道具", "外挂", "服务", "咨询", "设计",
	"制作", "维修", "安装", "代拍", "代购", "代发",
}

// itemEditRequestSpec 描述一次改价链路请求的端点、接口名、来源位点、日志标识与业务载荷。
type itemEditRequestSpec struct {
	// endpoint 是本次请求的完整端点地址；生产使用官方地址，本地回归测试可注入替身。
	endpoint string
	// api 是 MTOP 网关注册的接口名，作为查询参数 api 的取值。
	api string
	// spm 是来源位点参数，同时写入 spm_cnt 与 spm_pre。
	spm string
	// logID 是日志追踪参数，用于在平台侧区分该接口的调用来源。
	logID string
	// referer 是触发该请求的编辑页地址；Origin 必须由它推导，否则来源与真实触发页不一致。
	referer string
	// payload 是本次请求的 data 参数对象；它同时参与签名与请求体拼接，必须逐字节一致。
	payload map[string]any
}

// itemEditNotSentAwareError 按「此前每一轮是否都没有发出请求」决定是否给失败套上零请求标记。
// prefix 是失败原因的中文前缀；cause 是底层失败；notSent 表示到目前为止全部失败都属于零请求。
func itemEditNotSentAwareError(prefix string, cause error, notSent bool) error {
	// wrapped 保存带前缀的底层失败；错误链保留底层类型，凭证不会进入错误文本。
	wrapped := fmt.Errorf("%s: %w", prefix, cause)
	if !notSent {
		return wrapped
	}
	return errors.Join(wrapped, ErrItemEditNotSent)
}

// itemEditRunWithTokenRetry 执行一次改价链路请求，只在签名令牌过期时按上限恢复重试。
//
// call 接收本轮实际使用的凭证，返回业务结果、吸收 Set-Cookie 后的凭证与失败原因。
// 返回值依次为业务结果、最终凭证与失败原因；失败时业务结果为零值。
// 重试上限与下架端点共用同一常量，避免两条写链路出现不同的重试预算。
// 只有每一轮都在本地被拦下（平台零请求）时，最终失败才带零请求标记。
func itemEditRunWithTokenRetry[T any](c *ClientImpl, ctx context.Context, cookiesStr string, call func(currentCookies string) (T, string, error)) (T, string, error) {
	// zero 是失败路径统一返回的业务结果零值。
	var zero T
	// currentCookies 保存本轮请求实际使用的凭证，只在内存中流转，禁止写入日志或错误。
	currentCookies := cookiesStr
	// session 是同一业务请求内共享 Cookie 更新的可选会话；存在时以其合并状态为准。
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	}
	// lastFailure 保存最后一次失败原因，供令牌重试耗尽时回传调用方。
	var lastFailure error
	// everyFailureNotSent 记录到目前为止的每一次失败是否都属于平台零请求。
	everyFailureNotSent := true
	// attempt 是含首次在内的签名令牌恢复轮次序号。
	for attempt := 0; attempt < itemDownShelfMaxAttempts; attempt++ {
		// previousCookies 记录本次请求前的凭证，用于判断响应是否下发了新签名令牌。
		previousCookies := currentCookies
		// result、updatedCookies、callErr 分别是单次请求的业务结果、吸收 Set-Cookie 后的凭证与失败原因。
		result, updatedCookies, callErr := call(currentCookies)
		if updatedCookies != "" {
			currentCookies = updatedCookies
		}
		if callErr == nil {
			return result, currentCookies, nil
		}
		lastFailure = callErr
		if !errors.Is(callErr, ErrItemEditNotSent) {
			everyFailureNotSent = false
		}
		// 改价是平台写操作：除签名令牌过期外没有任何失败可以安全重试，
		// 风控、会话失效、平台拒绝与无法证明结果的失败都在这里立即返回。
		if !IsMTopTokenExpiredErr(callErr) {
			return zero, currentCookies, callErr
		}
		if attempt == itemDownShelfMaxAttempts-1 {
			break
		}
		// 响应未下发新令牌时主动刷新一次，避免用同一个过期签名重复请求。
		if !mtopTokenCookieChanged(previousCookies, currentCookies) {
			// refreshed、refreshErr 分别是令牌主动刷新结果与刷新失败原因。
			refreshed, refreshErr := c.RefreshTokenContext(ctx, currentCookies)
			if refreshErr != nil {
				// 令牌刷新本身不携带改价语义：只有此前每一轮都没有发出请求时，刷新失败才同样属于零请求。
				return zero, currentCookies, itemEditNotSentAwareError("商品改价 token 过期且刷新失败", refreshErr, everyFailureNotSent)
			}
			if refreshed != nil && refreshed.UpdatedCookies != "" {
				currentCookies = refreshed.UpdatedCookies
			}
		}
		// sleepErr 保存重试间隔等待被上下文取消的原因；取消发生在发出请求之前，沿用同一零请求判定。
		if sleepErr := sleepCtx(ctx, MTopRetryGap); sleepErr != nil {
			return zero, currentCookies, itemEditNotSentAwareError("商品改价重试等待被取消", sleepErr, everyFailureNotSent)
		}
	}
	return zero, currentCookies, itemEditNotSentAwareError("商品改价 token 重试失败", lastFailure, everyFailureNotSent)
}

// itemEditDetailEndpoint 返回读取端点地址；本地回归测试注入的替身优先于官方端点。
func (c *ClientImpl) itemEditDetailEndpoint() string {
	// endpoint 是测试注入的本地替身地址。
	endpoint := strings.TrimSpace(c.EditItemDetailURL)
	if endpoint == "" {
		return ItemEditDetailAPI
	}
	return endpoint
}

// itemEditPriceEndpoint 返回写入端点地址；本地回归测试注入的替身优先于官方端点。
func (c *ClientImpl) itemEditPriceEndpoint() string {
	// endpoint 是测试注入的本地替身地址。
	endpoint := strings.TrimSpace(c.EditItemPriceURL)
	if endpoint == "" {
		return ItemEditPriceAPI
	}
	return endpoint
}

// itemEditReferer 生成触发改价链路的 PC 编辑页地址；itemID 必须转义，避免空格与 & 破坏来源页。
func itemEditReferer(itemID string) string {
	return itemEditPublishPagePrefix + url.QueryEscape(itemID)
}

// itemEditCall 发出恰好一次已签名的改价链路请求。
//
// 返回值依次为 HTTP 状态码、解析后的顶层对象、吸收 Set-Cookie 后的凭证与失败原因。
// 失败原因已由协议层脱敏，不含凭证；签名令牌缺失时请求在本地被拦下，平台零请求。
func (c *ClientImpl) itemEditCall(ctx context.Context, cookiesStr string, spec itemEditRequestSpec) (int, map[string]any, string, error) {
	// signingCookies、requestCookies 分别是参与签名的 Cookie 和随请求发送的 Cookie；两者都禁止输出。
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookiesStr, spec.referer, spec.endpoint)
	// token 是从 Cookie 提取的 MTOP 签名令牌；为空说明凭证缺少 _m_h5_tk，无法签名。
	token := protocol.SignToken(signingCookies)
	if token == "" {
		// 令牌缺失时请求在本地就被拦下，平台收不到任何数据；因此同时给出令牌过期分类（供外层恢复重试）
		// 与零请求标记（供调用方区分「确定没发出」与「无法证明是否已执行」）。
		return 0, nil, cookiesStr, errors.Join(
			&MTopResponseError{Kind: MTopErrorTokenExpired, API: spec.api, Detail: "cookie 缺少 _m_h5_tk"},
			ErrItemEditNotSent,
		)
	}
	// rawData、marshalErr 分别是序列化后的请求原文与理论上仅可能由未来字段变更引入的错误。
	rawData, marshalErr := json.Marshal(spec.payload)
	if marshalErr != nil {
		return 0, nil, cookiesStr, fmt.Errorf("序列化商品改价请求: %w", marshalErr)
	}
	// dataValue 是同时参与签名与请求体拼接的 data 参数原文；两者必须逐字节一致，否则平台验签失败。
	dataValue := string(rawData)
	// timestamp 是签名使用的毫秒时间戳文本，必须与签名取自同一次取值。
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// signature 是按时间戳、令牌与正文生成的请求签名，禁止回显。
	signature := protocol.GenerateSign(timestamp, token, dataValue)
	// query 是 MTOP H5 网关要求的查询参数。
	query := url.Values{}
	query.Set("jsv", "2.7.2")
	query.Set("appKey", protocol.SignAppKey)
	query.Set("t", timestamp)
	query.Set("sign", signature)
	query.Set("v", itemEditVersion)
	query.Set("type", "originaljson")
	query.Set("accountSite", "xianyu")
	query.Set("dataType", "json")
	query.Set("timeout", "20000")
	query.Set("api", spec.api)
	query.Set("sessionOption", "AutoLoginOnly")
	query.Set("spm_cnt", spec.spm)
	query.Set("spm_pre", spec.spm)
	query.Set("log_id", spec.logID)
	// request、requestErr 是带取消语义的表单 POST 请求与构造失败原因。
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost,
		spec.endpoint+"?"+query.Encode(),
		strings.NewReader("data="+url.QueryEscape(dataValue)))
	if requestErr != nil {
		return 0, nil, cookiesStr, requestErr
	}
	setCommonHeaders(request, requestCookies)
	// setCommonHeaders 写死官网首页来源；改价链路必须覆盖为编辑页，否则来源与真实触发页不一致。
	request.Header.Set("Referer", spec.referer)
	// parsedReferer、parseErr 是来源页的解析结果与解析失败原因；解析失败时保留首页来源而不是伪造同源。
	if parsedReferer, parseErr := url.Parse(spec.referer); parseErr == nil && parsedReferer.Scheme != "" && parsedReferer.Host != "" {
		request.Header.Set("Origin", parsedReferer.Scheme+"://"+parsedReferer.Host)
	}
	// response、doErr 是平台 HTTP 响应与传输错误；传输失败无法证明平台是否已执行。
	response, doErr := c.httpClientWithTimeout(itemEditTimeout).Do(request)
	if doErr != nil {
		return 0, nil, cookiesStr, fmt.Errorf("商品改价请求失败: %w", doErr)
	}
	defer response.Body.Close()
	// updatedCookies 是吸收平台 Set-Cookie 后的最新凭证。
	updatedCookies := absorbMTopResponseCookies(ctx, cookiesStr, response)
	// body、readErr 是受限长度的响应正文与读取失败原因。
	body, readErr := readMTopBody(response)
	if readErr != nil {
		return response.StatusCode, nil, updatedCookies, c.mtopResponseFailureWithCause(spec.api, response.StatusCode, nil, "读取响应失败", readErr)
	}
	// decoded 是响应的完整顶层解析结果；本链路需要按字段名读取 data，因此不做最小结构裁剪。
	var decoded map[string]any
	// decodeErr 是响应 JSON 解析失败原因；解析失败无法证明平台是否已执行。
	if decodeErr := json.Unmarshal(body, &decoded); decodeErr != nil {
		return response.StatusCode, nil, updatedCookies, c.mtopResponseFailureWithCause(spec.api, response.StatusCode, nil, "JSON 解析失败", decodeErr)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return response.StatusCode, decoded, updatedCookies, c.mtopResponseFailure(spec.api, response.StatusCode, retFromDecoded(decoded), "HTTP 状态异常")
	}
	return response.StatusCode, decoded, updatedCookies, nil
}

// itemEditSnapshotPriceCents 解析快照中的当前售价，单位为分。
// 返回值依次为售价与解析成功标记；价格节点或字段缺失、非整数、非正数时都算解析失败。
func itemEditSnapshotPriceCents(snapshot map[string]any) (int64, bool) {
	// price 是快照里的价格节点。
	price := mapFromAny(snapshot["itemPriceDTO"])
	if price == nil {
		return 0, false
	}
	// original、exists 分别是平台返回的售价原文与存在标记。
	original, exists := price["priceInCent"]
	if !exists {
		return 0, false
	}
	// cents、parseErr 是把原文解析成整数的结果与解析失败原因。
	cents, parseErr := strconv.ParseInt(strings.TrimSpace(mtopString(original)), 10, 64)
	if parseErr != nil || cents <= 0 {
		return 0, false
	}
	return cents, true
}

// itemEditInt64 把快照里的数量类字段解析成整数；返回值依次为解析结果与解析成功标记。
func itemEditInt64(value any) (int64, bool) {
	// parsed、parseErr 是把字段文本解析成整数的结果与解析失败原因。
	parsed, parseErr := strconv.ParseInt(strings.TrimSpace(mtopString(value)), 10, 64)
	if parseErr != nil {
		return 0, false
	}
	return parsed, true
}

// itemEditVirtualCategoryReason 描述快照为什么无法确认为实物类目。
// 它只给使用者看，不含凭证与商品标题正文；空串表示快照已确认为实物类目。
type itemEditVirtualCategoryReason string

// 拒绝原因常量：每个常量对应 itemEditIsVirtualCategory 里的一条判定，
// 让使用者能区分「类目本身是虚拟的」与「快照形态超出实测范围」，
// 而不是只看到一句无法确认为实物类目。
const (
	// itemEditVirtualReasonNoCategory 表示快照没有类目节点，类目事实缺失。
	itemEditVirtualReasonNoCategory itemEditVirtualCategoryReason = "快照缺少 itemCatDTO 类目节点"
	// itemEditVirtualReasonEmptyCategory 表示类目标识或类目名为空。
	itemEditVirtualReasonEmptyCategory itemEditVirtualCategoryReason = "类目标识或类目名为空"
	// itemEditVirtualReasonKeyword 表示类目名命中虚拟或服务类关键词；这类商品平台可能直接拦下改价。
	itemEditVirtualReasonKeyword itemEditVirtualCategoryReason = "类目名命中虚拟或服务类关键词"
	// itemEditVirtualReasonItemType 表示商品类型不是实测实物取值。
	itemEditVirtualReasonItemType itemEditVirtualCategoryReason = "商品类型 itemTypeStr 不是实测实物取值"
	// itemEditVirtualReasonNoResellNode 表示快照缺少转卖信息节点，形态超出本仓库实测范围。
	// 这是保守误拒最可能命中的一条：平台可能对某些实物类目不下发该节点。
	itemEditVirtualReasonNoResellNode itemEditVirtualCategoryReason = "快照缺少 itemResellDO 转卖信息节点，形态超出实测范围"
)

// itemEditIsVirtualCategory 判断快照是否无法确认为实物类目，并给出具体原因。
//
// 判定规则（保守，宁可误拒不可误放）：只有同时满足下列四条才认定实物，否则一律按虚拟类目处理。
//  1. itemCatDTO 存在，且 catId 与 catName 均非空；
//  2. catName 不命中 itemEditVirtualCategoryKeywords 中的任何关键词；
//  3. itemTypeStr 精确等于实测实物取值 "b"；
//  4. itemResellDO 节点存在（editDetail 实测具备该节点，缺失说明快照形态超出实测范围）。
//
// 依据：本仓库唯一实测通过的样本是实物类目单规格在售商品；虚拟类目改价没有任何实测证据，
// 外部线索指向虚拟类目可能被 FAIL_BIZ_PC_NOT_SUPPORT_PUBLISH_OR_EDIT 拦下。
// 平台字段无法穷举枚举，这正是本规则默认拒绝、只对实测形态放行的原因。
//
// 返回值是非空的中文拒绝原因；空串表示已确认为实物类目。
// 返回原因而不只是布尔，是为了让使用者能自己判断「该不该去平台手工改价」：
// 命中关键词与缺少转卖节点的后果完全不同，前者是平台规则，后者只是本仓库证据不足。
func itemEditIsVirtualCategory(snapshot map[string]any) itemEditVirtualCategoryReason {
	// cat 是快照里的类目节点；缺失即无法确认类目。
	cat := mapFromAny(snapshot["itemCatDTO"])
	if cat == nil {
		return itemEditVirtualReasonNoCategory
	}
	// catID、catName 分别是平台给出的类目标识与类目名称。
	catID, catName := strings.TrimSpace(mtopString(cat["catId"])), strings.TrimSpace(mtopString(cat["catName"]))
	if catID == "" || catName == "" {
		return itemEditVirtualReasonEmptyCategory
	}
	// keyword 是关键词表中的单个词；命中即按虚拟或服务类处理。
	for _, keyword := range itemEditVirtualCategoryKeywords {
		if strings.Contains(catName, keyword) {
			return itemEditVirtualReasonKeyword
		}
	}
	// itemTypeStr 是平台给出的商品类型文本；只有实测取值才算实物。
	if strings.TrimSpace(mtopString(snapshot["itemTypeStr"])) != itemEditPhysicalItemTypeStr {
		return itemEditVirtualReasonItemType
	}
	// exists 表示快照是否给出转卖信息节点；缺失说明快照形态超出实测范围，按无法确认处理。
	if _, exists := snapshot["itemResellDO"]; !exists {
		return itemEditVirtualReasonNoResellNode
	}
	return ""
}

// itemEditWarnUnconfirmed 在写成功后回读失败时记录不含凭证的告警；写结果本身不被推翻。
func itemEditWarnUnconfirmed(c *ClientImpl, itemID string, cause error) {
	// logger 是当前客户端的安全日志器；未设置时使用进程默认日志器。
	logger := c.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Warn("在售改价回读确认失败", "log_source", "mtop", "item_id", itemID, "reason", sanitizeMTopText(cause.Error()))
}

// editItemDetailOnce 执行一次已签名的读取请求并把响应解析成最小安全视图。
//
// 返回值依次为解析后的详情、吸收 Set-Cookie 后的凭证与失败原因。
// 平台 ret 必须包含成功标记且 data 必须是对象；快照缺少可解析的售价时同样按失败处理，
// 因为改价基线无法确认时继续写入会得到无法核对的结果。
func (c *ClientImpl) editItemDetailOnce(ctx context.Context, cookiesStr, itemID string) (*ItemEditDetail, string, error) {
	// _、decoded、updatedCookies、callErr 分别是已由 itemEditCall 判定的 HTTP 状态、顶层解析结果、最新凭证与失败原因。
	_, decoded, updatedCookies, callErr := c.itemEditCall(ctx, cookiesStr, itemEditRequestSpec{
		endpoint: c.itemEditDetailEndpoint(),
		api:      itemEditDetailAPIName,
		spm:      itemEditDetailSPM,
		logID:    itemEditDetailLogID,
		referer:  itemEditReferer(itemID),
		payload:  map[string]any{"itemId": itemID},
	})
	if callErr != nil {
		return nil, updatedCookies, callErr
	}
	// ret 是平台业务返回码列表；不含成功标记时按统一规则分类，风控与会话失效不能被吞掉。
	ret := retFromDecoded(decoded)
	if !hasMTopSuccess(ret) {
		return nil, updatedCookies, c.mtopResponseFailure(itemEditDetailAPIName, http.StatusOK, ret, "平台 ret 未包含 SUCCESS")
	}
	// snapshot 是 editDetail 的业务数据；它必须原样保留，供写载荷全量回填。
	snapshot := mapFromAny(decoded["data"])
	if snapshot == nil {
		return nil, updatedCookies, c.mtopResponseFailure(itemEditDetailAPIName, http.StatusOK, ret, "平台未返回 data 对象，无法构造可编辑详情")
	}
	// priceCents、priceOK 分别是解析出的当前售价（单位：分）与解析成功标记。
	priceCents, priceOK := itemEditSnapshotPriceCents(snapshot)
	if !priceOK {
		return nil, updatedCookies, c.mtopResponseFailure(itemEditDetailAPIName, http.StatusOK, ret, "快照缺少可解析的 itemPriceDTO.priceInCent，无法确认改价基线")
	}
	// quantity 是快照给出的库存数量；无法解析时记为 0，本链路不据此做任何判定。
	quantity, _ := itemEditInt64(snapshot["quantity"])
	// skuRows 是规格行列表；非空即视为多规格。
	skuRows, _ := snapshot["itemSkuList"].([]any)
	// snapshotItemID 是快照自带的商品标识；缺失时退回调用方给出的标识。
	snapshotItemID := mtopString(snapshot["itemId"])
	if snapshotItemID == "" {
		snapshotItemID = itemID
	}
	// virtualReason 是快照无法确认为实物类目的具体原因；空串表示已确认实物。
	virtualReason := itemEditIsVirtualCategory(snapshot)
	return &ItemEditDetail{
		ItemID:        snapshotItemID,
		ItemStatus:    mtopString(snapshot["itemStatus"]),
		PriceCents:    priceCents,
		Quantity:      quantity,
		HasSKU:        len(skuRows) > 0,
		IsVirtual:     virtualReason != "",
		VirtualReason: string(virtualReason),
		Snapshot:      snapshot,
	}, updatedCookies, nil
}

// editItemDetailWithCookies 读取一次可编辑详情，并在签名令牌过期时按上限恢复重试。
// 返回值依次为详情、最终凭证与失败原因；需要保留凭证轮换的调用方必须使用本方法而不是公开的 EditItemDetail。
func (c *ClientImpl) editItemDetailWithCookies(ctx context.Context, cookiesStr, itemID string) (*ItemEditDetail, string, error) {
	return itemEditRunWithTokenRetry(c, ctx, cookiesStr, func(cookies string) (*ItemEditDetail, string, error) {
		return c.editItemDetailOnce(ctx, cookies, itemID)
	})
}

// editItemPriceOnce 执行一次已签名的写入请求并判定平台结果。
//
// 成功判定以平台 ret 为准：edit 响应不是商品快照，不能据此判定任何商品状态（实测反例：
// edit 响应里 supportBargainPrice=false 而回读 editDetail 仍为 true）。
// 只有 ret 成功且平台明确给出布尔型 data.success=false 时才认定「平台明确拒绝、商品价格未变」；
// 该拒绝判据未在真实账号实测，字段缺失或非布尔时一律按写成功处理，最终是否生效由回读确认。
// 返回值依次为吸收 Set-Cookie 后的凭证与失败原因。
func (c *ClientImpl) editItemPriceOnce(ctx context.Context, cookiesStr, itemID string, payload map[string]any) (string, error) {
	// _、decoded、updatedCookies、callErr 分别是已由 itemEditCall 判定的 HTTP 状态、顶层解析结果、最新凭证与失败原因。
	_, decoded, updatedCookies, callErr := c.itemEditCall(ctx, cookiesStr, itemEditRequestSpec{
		endpoint: c.itemEditPriceEndpoint(),
		api:      itemEditPriceAPIName,
		spm:      itemEditPriceSPM,
		logID:    itemEditPriceLogID,
		referer:  itemEditReferer(itemID),
		payload:  payload,
	})
	if callErr != nil {
		return updatedCookies, callErr
	}
	// ret 是平台业务返回码列表；不含成功标记时按统一规则分类，风控与会话失效不能被吞掉。
	ret := retFromDecoded(decoded)
	if !hasMTopSuccess(ret) {
		return updatedCookies, c.mtopResponseFailure(itemEditPriceAPIName, http.StatusOK, ret, "平台 ret 未包含 SUCCESS")
	}
	// data 是 edit 响应的业务数据；它不是商品快照，只用于识别平台明确拒绝。
	data := mapFromAny(decoded["data"])
	if data == nil {
		return updatedCookies, nil
	}
	// applied、isBool 分别是平台给出的生效标志与「该标志确为 bool」的标记。
	if applied, isBool := data["success"].(bool); isBool && !applied {
		return updatedCookies, ErrItemEditRejected
	}
	return updatedCookies, nil
}

// EditItemDetail 读取一件商品的可编辑详情快照。
//
// 返回的 Snapshot 是全量原始快照，只允许用于构造写载荷，禁止写入日志、错误或任何响应。
// 需要保留响应 Set-Cookie 轮换的调用方必须走 EditItemPrice 或携带 Cookie 会话上下文。
func (c *ClientImpl) EditItemDetail(ctx context.Context, cookiesStr, itemID string) (*ItemEditDetail, error) {
	// normalizedItemID 是去除首尾空白后的商品标识，它决定请求载荷、签名正文与来源页地址。
	normalizedItemID := strings.TrimSpace(itemID)
	if normalizedItemID == "" {
		return nil, fmt.Errorf("%w: 商品标识不能为空", ErrItemEditNotSent)
	}
	// detail、_、detailErr 分别是详情快照、被丢弃的凭证轮换与失败原因。
	detail, _, detailErr := c.editItemDetailWithCookies(ctx, cookiesStr, normalizedItemID)
	return detail, detailErr
}

// EditItemPrice 降低一件在售商品的价格，并回读确认平台实际生效的售价。
//
// 一次调用恰好发起「读快照 → 写编辑 → 回读确认」三次平台请求，无循环、无并发、无批量、无定时重放。
// itemID 去首尾空白后必须非空、newPriceCents 必须是不小于 1 的整数（单位：分）；
// 参数无效、快照判定为虚拟类目、多规格、非在售或目标价不低于平台快照售价时都在本地拒绝，绝不发出写请求。
// 只有签名令牌过期才按既有上限恢复重试；风控、会话失效与其他平台失败立即返回。
// 写请求已返回成功 ret 后回读失败不得推翻写结果：结果里的 AppliedPriceCents 填入目标值并记录告警。
// 回读成功但售价与目标不符时返回普通错误：无法证明是否生效，调用方必须禁止自动重放。
func (c *ClientImpl) EditItemPrice(ctx context.Context, cookiesStr, itemID string, newPriceCents int64) (*ItemEditPriceResult, error) {
	// normalizedItemID 是去除首尾空白后的商品标识，它决定请求载荷、签名正文与来源页地址。
	normalizedItemID := strings.TrimSpace(itemID)
	if normalizedItemID == "" {
		return nil, fmt.Errorf("%w: 改价商品标识不能为空", ErrItemEditNotSent)
	}
	if newPriceCents <= 0 {
		return nil, fmt.Errorf("%w: 目标售价必须是不小于 1 的整数（单位：分），实际=%d", ErrItemEditNotSent, newPriceCents)
	}
	// currentCookies 保存本链路实际使用的凭证，只在内存中流转，禁止写入日志或错误。
	currentCookies := cookiesStr
	// session 是同一业务请求内共享 Cookie 更新的可选会话；存在时以其合并状态为准。
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	}
	// detail、detailCookies、detailErr 分别是提交前的快照、读取后吸收 Set-Cookie 的凭证与读取失败原因。
	detail, detailCookies, detailErr := c.editItemDetailWithCookies(ctx, currentCookies, normalizedItemID)
	if detailCookies != "" {
		currentCookies = detailCookies
	}
	if detailErr != nil {
		return nil, detailErr
	}
	// 四道本地闸门按虚拟类目、多规格、非在售、只降不涨的顺序判定；任何一道不通过都不得发出写请求。
	// 虚拟类目拒绝必须带上具体原因：使用者需要知道是平台规则还是本仓库证据不足，才能决定是否手工到平台改价。
	if detail.IsVirtual {
		return nil, errors.Join(
			fmt.Errorf("%w: %s", ErrItemEditVirtualCategory, detail.VirtualReason),
			&ItemEditGateError{BeforePriceCents: detail.PriceCents, Reason: detail.VirtualReason, SafeDetail: detail.VirtualReason},
			ErrItemEditNotSent)
	}
	if detail.HasSKU {
		return nil, errors.Join(
			fmt.Errorf("%w: itemSkuList 非空", ErrItemEditMultiSKU),
			&ItemEditGateError{BeforePriceCents: detail.PriceCents, Reason: "itemSkuList 非空"},
			ErrItemEditNotSent)
	}
	if detail.ItemStatus != itemEditOnSaleStatus {
		return nil, errors.Join(
			fmt.Errorf("%w: itemStatus=%q", ErrItemEditNotOnSale, detail.ItemStatus),
			&ItemEditGateError{BeforePriceCents: detail.PriceCents, Reason: fmt.Sprintf("itemStatus=%q", detail.ItemStatus)},
			ErrItemEditNotSent)
	}
	// 只降不涨闸门必须在这里（写请求发出之前）用平台快照判定：
	// 快照是本次链路唯一可信的价格事实，写成功之后再判定就意味着涨价已经真实发生且无法回滚。
	if newPriceCents >= detail.PriceCents {
		return nil, errors.Join(
			fmt.Errorf("%w: 平台快照售价=%d 改价目标=%d（单位：分）",
				ErrItemEditNotDecrease, detail.PriceCents, newPriceCents),
			&ItemEditGateError{BeforePriceCents: detail.PriceCents,
				Reason: fmt.Sprintf("平台快照售价=%d 改价目标=%d（单位：分）", detail.PriceCents, newPriceCents)},
			ErrItemEditNotSent)
	}
	// payload 是以快照为底、只改价格后的全量覆盖载荷；buildErr 是构造失败原因。
	payload, buildErr := itemEditBuildPayload(detail.Snapshot, normalizedItemID, newPriceCents)
	if buildErr != nil {
		return nil, errors.Join(fmt.Errorf("构造改价载荷失败: %w", buildErr), ErrItemEditNotSent)
	}
	// _、writeCookies、writeErr 分别是写入请求的占位结果、吸收 Set-Cookie 后的凭证与失败原因。
	_, writeCookies, writeErr := itemEditRunWithTokenRetry(c, ctx, currentCookies, func(cookies string) (struct{}, string, error) {
		// updated、callErr 分别是本次写入请求吸收 Set-Cookie 后的凭证与失败原因。
		updated, callErr := c.editItemPriceOnce(ctx, cookies, normalizedItemID, payload)
		return struct{}{}, updated, callErr
	})
	if writeCookies != "" {
		currentCookies = writeCookies
	}
	if writeErr != nil {
		return nil, writeErr
	}
	// after、afterCookies、afterErr 分别是回读快照、回读吸收 Set-Cookie 后的凭证与回读失败原因。
	after, afterCookies, afterErr := c.editItemDetailWithCookies(ctx, currentCookies, normalizedItemID)
	if afterCookies != "" {
		currentCookies = afterCookies
	}
	if afterErr != nil {
		// 写请求已返回成功 ret，回读失败不得推翻写结果；只记录告警并按目标值回报。
		itemEditWarnUnconfirmed(c, normalizedItemID, afterErr)
		return &ItemEditPriceResult{UpdatedCookies: currentCookies, BeforePriceCents: detail.PriceCents, AppliedPriceCents: newPriceCents}, nil
	}
	if after.PriceCents != newPriceCents {
		return nil, fmt.Errorf("回读售价与目标不符：平台实际=%d 目标=%d（单位：分）；无法证明是否生效，禁止自动重放",
			after.PriceCents, newPriceCents)
	}
	return &ItemEditPriceResult{UpdatedCookies: currentCookies, BeforePriceCents: detail.PriceCents, AppliedPriceCents: after.PriceCents}, nil
}
