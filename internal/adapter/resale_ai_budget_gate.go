package adapter

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// ErrResaleAIBudgetExceeded 是转卖 AI 预算耗尽的哨兵错误，别名自 db 层以便 adapter 调用方统一用 errors.Is 判定并走规则降级。
var ErrResaleAIBudgetExceeded = db.ErrResaleAIBudgetExceeded

// 转卖 AI 预算上限对应的用户偏好键名；四个键的值均为非负整数字符串，0 或缺失表示该维度不受限。
const (
	resaleAISettingMaxCallsPerSession      = "resale_ai_max_calls_per_session"
	resaleAISettingMaxCallsPerRequest      = "resale_ai_max_calls_per_request"
	resaleAISettingMaxDurationMSPerSession = "resale_ai_max_duration_ms_per_session"
	resaleAISettingMaxDurationMSPerRequest = "resale_ai_max_duration_ms_per_request"
)

// resaleBudgetSettleTimeout 是单次预算结算写库的最长等待时间，避免慢库无限占用收尾 goroutine。
const resaleBudgetSettleTimeout = 2 * time.Second

// resaleBudgetScopeIDMaxLen 是预算计数器 scope_id 列允许的最大字符长度（VARCHAR(128) 留安全余量）。
const resaleBudgetScopeIDMaxLen = 120

// noopResaleBudgetSettle 是不受预算约束或无需结算时的空操作闭包，保证调用方可以直接 defer 调用而不必判 nil。
func noopResaleBudgetSettle(_ int64) {}

// resaleAIBudgetStore 是预算闸门所需的最小预算仓储能力，便于单元测试用内存假实现验证并发与取消语义。
type resaleAIBudgetStore interface {
	// Reserve 在本地数据库事务内原子预留一次模型调用的次数与耗时额度。
	Reserve(ctx context.Context, userID int64, sessionScope, requestScope db.ResaleAIBudgetScope, limits db.ResaleAIBudgetLimits) (*db.ResaleAIBudgetReservation, error)
	// Settle 在模型请求结束后释放预留并写入封顶后的实际耗时。
	Settle(ctx context.Context, userID int64, reservation db.ResaleAIBudgetReservation, actualMS int64) error
}

// resaleBudgetSettingsReader 是预算闸门读取用户上限配置的最小设置读取能力。
type resaleBudgetSettingsReader interface {
	// ListUser 读取指定用户的全部偏好键值；键不存在表示未配置。
	ListUser(ctx context.Context, userID int64) (map[string]string, error)
}

// ResaleAIBudgetGate 是转卖 AI 模型请求前的用户级预算闸门。
// 构造完成后字段只读，可被多个 goroutine 并发调用；跨进程/跨 goroutine 的额度原子性由底层 DB 条件更新与事务保证。
// 本闸门只访问本地数据库，绝不向闲鱼或任何外部平台发出请求；ScopeID 只存随机十六进制或其 SHA-256 摘要。
type ResaleAIBudgetGate struct {
	// budget 是执行预留与结算的窄预算仓储。
	budget resaleAIBudgetStore
	// settings 是读取用户四项上限配置的设置仓储。
	settings resaleBudgetSettingsReader
	// logger 输出配置非法、设置读取失败与结算失败的告警；预算耗尽只输出 Debug 防止刷屏。
	logger *slog.Logger
}

// NewResaleAIBudgetGate 基于聚合 Store 构造预算闸门；store 或 store.ResaleAIBudget 为空时返回 nil（调用方按不受限处理）。
func NewResaleAIBudgetGate(store *db.Store, logger *slog.Logger) *ResaleAIBudgetGate {
	if store == nil || store.ResaleAIBudget == nil {
		return nil
	}
	return newResaleAIBudgetGateWithPorts(store.ResaleAIBudget, NewSettingsRepository(store), logger)
}

// newResaleAIBudgetGateWithPorts 用注入的窄端口构造预算闸门，logger 为空时回落到默认日志器。
func newResaleAIBudgetGateWithPorts(budget resaleAIBudgetStore, settings resaleBudgetSettingsReader, logger *slog.Logger) *ResaleAIBudgetGate {
	// activeLogger 保证非 nil，供后续告警与调试日志安全调用。
	activeLogger := logger
	if activeLogger == nil {
		activeLogger = slog.Default()
	}
	return &ResaleAIBudgetGate{budget: budget, settings: settings, logger: activeLogger}
}

// ReserveCall 在一次模型 HTTP 请求发出前检查并预留用户级预算。
// 返回的 settle 非 nil（仅当 err != nil 时为 nil），内部用 sync.Once 保证幂等，并用 context.WithoutCancel 脱离请求取消信号完成本地结算。
// 行为约定：
//   - 闸门未装配、userID<=0 或四项上限全为 0（默认）时直接放行，零 Reserve 调用、计数表零新增行。
//   - 设置读取失败、Reserve 非额度类数据库错误一律 fail-closed 返回错误（不发模型请求、不写模型用量账本）。
//   - 额度耗尽返回 ErrResaleAIBudgetExceeded，由上层应用既有降级路径回退规则解析/文案，不覆盖原文、不记用量账本。
func (g *ResaleAIBudgetGate) ReserveCall(ctx context.Context, userID int64, sessionID, requestID string) (settle func(actualMS int64), err error) {
	if g == nil || g.budget == nil || g.settings == nil || userID <= 0 {
		return noopResaleBudgetSettle, nil
	}
	// baseCtx 保证后续派生超时上下文不为 nil。
	baseCtx := ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	// values、listErr 分别是当前用户设置快照及其读取错误；读取失败必须 fail-closed。
	values, listErr := g.settings.ListUser(baseCtx, userID)
	if listErr != nil {
		g.logger.Warn("读取转卖 AI 预算设置失败，本次模型请求不予放行", "err", listErr)
		return nil, listErr
	}
	// limits 保存 parseLimits 解析出的会话与请求四项预算上限。
	limits := g.parseLimits(userID, values)
	if limits.Unrestricted() {
		return noopResaleBudgetSettle, nil
	}
	// sessionScopeID、requestScopeID 分别是规范化后的会话与请求作用域标识，长度受控且不含原文或凭证。
	sessionScopeID := normalizeResaleBudgetScopeID(sessionID)
	// requestScopeID 保存规范化后的预算作用域标识（已去空白并限制长度）。
	requestScopeID := normalizeResaleBudgetScopeID(requestID)
	// reservation 与 reserveErr 分别保存预算仓储 Reserve 返回的预留凭证与预留错误。
	reservation, reserveErr := g.budget.Reserve(baseCtx, userID,
		db.ResaleAIBudgetScope{ScopeType: db.ResaleAIBudgetScopeSession, ScopeID: sessionScopeID},
		db.ResaleAIBudgetScope{ScopeType: db.ResaleAIBudgetScopeRequest, ScopeID: requestScopeID},
		limits)
	if errors.Is(reserveErr, db.ErrResaleAIBudgetExceeded) {
		g.logger.Debug("转卖 AI 用户预算已耗尽，本次模型请求熔断降级", "user_id", userID)
		return nil, ErrResaleAIBudgetExceeded
	}
	if reserveErr != nil {
		g.logger.Warn("转卖 AI 预算预留失败，本次模型请求不予放行", "user_id", userID, "err", reserveErr)
		return nil, reserveErr
	}
	// reserved 是本次成功预留的快照，供结算闭包原样回传 GrantMS。
	reserved := *reservation
	// once 保证模型调用方无论走成功还是异常分支重复触发结算都最多写库一次。
	var once sync.Once
	return func(actualMS int64) {
		once.Do(func() {
			// settleCtx 脱离原请求取消信号，保证请求超时/取消后仍能把预留耗时释放回计数器。
			settleCtx, cancel := context.WithTimeout(context.WithoutCancel(baseCtx), resaleBudgetSettleTimeout)
			defer cancel()
			// settleErr 保存预算仓储 Settle 返回的结算错误，非空时仅记录告警。
			if settleErr := g.budget.Settle(settleCtx, userID, reserved, actualMS); settleErr != nil {
				g.logger.Warn("转卖 AI 预算结算失败，计数器预留耗时待空闲清理", "user_id", userID, "err", settleErr)
			}
		})
	}, nil
}

// parseLimits 解析四个用户预算键；非纯数字、负数或超范围值该维度按 0（不受限）处理并记录不含原始值含义的告警。
func (g *ResaleAIBudgetGate) parseLimits(userID int64, values map[string]string) db.ResaleAIBudgetLimits {
	// callsSession 是单个操作会话的最大模型调用次数上限。
	callsSession, okCallsSession := parseResaleBudgetUint(values[resaleAISettingMaxCallsPerSession], 31)
	if !okCallsSession {
		g.logger.Warn("转卖 AI 预算配置非法，该维度按不受限处理", "user_id", userID, "key", resaleAISettingMaxCallsPerSession, "reason", "非纯数字或超出允许范围")
	}
	// callsRequest 是单次转卖 AI 请求的最大模型调用次数上限。
	callsRequest, okCallsRequest := parseResaleBudgetUint(values[resaleAISettingMaxCallsPerRequest], 31)
	if !okCallsRequest {
		g.logger.Warn("转卖 AI 预算配置非法，该维度按不受限处理", "user_id", userID, "key", resaleAISettingMaxCallsPerRequest, "reason", "非纯数字或超出允许范围")
	}
	// durationSession 是单个操作会话的最大累计模型耗时（毫秒）上限。
	durationSession, okDurationSession := parseResaleBudgetUint(values[resaleAISettingMaxDurationMSPerSession], 63)
	if !okDurationSession {
		g.logger.Warn("转卖 AI 预算配置非法，该维度按不受限处理", "user_id", userID, "key", resaleAISettingMaxDurationMSPerSession, "reason", "非纯数字或超出允许范围")
	}
	// durationRequest 是单次转卖 AI 请求的最大累计模型耗时（毫秒）上限。
	durationRequest, okDurationRequest := parseResaleBudgetUint(values[resaleAISettingMaxDurationMSPerRequest], 63)
	if !okDurationRequest {
		g.logger.Warn("转卖 AI 预算配置非法，该维度按不受限处理", "user_id", userID, "key", resaleAISettingMaxDurationMSPerRequest, "reason", "非纯数字或超出允许范围")
	}
	return db.ResaleAIBudgetLimits{
		MaxCallsPerSession:      int(callsSession),
		MaxCallsPerRequest:      int(callsRequest),
		MaxDurationMSPerSession: int64(durationSession),
		MaxDurationMSPerRequest: int64(durationRequest),
	}
}

// parseResaleBudgetUint 解析非负整数字符串；空串合法返回 0，负数、正号、内嵌空白、小数或溢出返回 ok=false。
func parseResaleBudgetUint(raw string, bitSize int) (uint64, bool) {
	// trimmed 是去除首尾空白后的配置文本；空串表示未设置上限。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, true
	}
	// index 遍历每个字节确保只含 ASCII 数字 '0'..'9'，拒绝 "+5"、"-1"、"1e3" 等 ParseUint 可能放行的变体。
	for index := 0; index < len(trimmed); index++ {
		if trimmed[index] < '0' || trimmed[index] > '9' {
			return 0, false
		}
	}
	// parsed 是按指定位宽解析后的无符号整数值。
	parsed, err := strconv.ParseUint(trimmed, 10, bitSize)
	if err != nil {
		return 0, false
	}
	return parsed, true
}

// normalizeResaleBudgetScopeID 把外部传入的作用域标识收敛为不超过 120 字符的安全标识：空值生成随机 hex，超长转 SHA-256 hex。
func normalizeResaleBudgetScopeID(raw string) string {
	// trimmed 是去除首尾空白后的作用域标识。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return newResaleBudgetHexID()
	}
	if len(trimmed) > resaleBudgetScopeIDMaxLen {
		// sum 是不可逆的 SHA-256 摘要，防止把外部传入的长字符串原文写入预算表。
		sum := sha256.Sum256([]byte(trimmed))
		return hex.EncodeToString(sum[:])
	}
	return trimmed
}

// newResaleBudgetHexID 生成 32 位小写十六进制随机标识，绝不包含业务原文。
func newResaleBudgetHexID() string {
	// buf 保存 16 字节随机数。
	buf := make([]byte, 16)
	// err 保存 rand.Read 计算/调用得到的对应结果值与伴随状态。
	if _, err := rand.Read(buf); err != nil {
		// sum 在随机源故障时以当前纳秒时间戳摘要兜底，保证非空且长度稳定。
		sum := sha256.Sum256([]byte(strconv.FormatInt(time.Now().UnixNano(), 10)))
		return hex.EncodeToString(sum[:16])
	}
	return hex.EncodeToString(buf)
}

// resaleBudgetRequestScopeID 为一次模型请求生成独立的请求作用域标识。
func resaleBudgetRequestScopeID() string {
	return newResaleBudgetHexID()
}

// resaleBudgetSessionScopeID 优先读取业务上下文中的转卖预算会话标识，未携带时为单次调用生成独立标识。
func resaleBudgetSessionScopeID(ctx context.Context) string {
	// sessionID 是应用层在录入候选等业务入口写入的同操作会话标识。
	sessionID := resaleapp.AIBudgetSessionID(ctx)
	if sessionID != "" {
		return sessionID
	}
	return newResaleBudgetHexID()
}
