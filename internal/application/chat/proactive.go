package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ProactiveBlock 是调用方可消费的阻断分类和剩余冷却，不包含平台原文。
type ProactiveBlock struct {
	// Kind 区分详情拥堵、登录失效和安全验证。
	Kind string
	// Seconds 是本次检查时仍需等待的整秒数。
	Seconds int64
}

// Error 返回固定分类描述而不拼接外部错误。
func (b *ProactiveBlock) Error() string { return b.Unwrap().Error() }

// Unwrap 保持普通限流与安全验证走不同的应用错误分支。
func (b *ProactiveBlock) Unwrap() error {
	if b.Kind == "detail_busy" {
		return ErrProactiveRateLimited
	}
	return ErrProactiveRiskBlocked
}

var (
	// ErrProactiveUnavailable 表示主动开聊底座所需仓储或发送端口尚未装配。
	ErrProactiveUnavailable = errors.New("主动开聊服务未启用")
	// ErrProactiveInvalid 表示主动开聊请求参数不符合约束。
	ErrProactiveInvalid = errors.New("主动开聊参数无效")
	// ErrProactiveForbidden 表示当前管理用户不拥有指定执行账号。
	ErrProactiveForbidden = errors.New("无权操作该执行账号")
	// ErrSessionCreatorUnavailable 表示未命中本地已有会话且新建会话端口尚未接入真实协议。
	ErrSessionCreatorUnavailable = errors.New("新建闲鱼会话能力尚未接入")
	// ErrProactiveDuplicate 表示同账号对同一商品与卖家已发起过主动开聊。
	ErrProactiveDuplicate = errors.New("同一商品与卖家已发起过主动开聊")
	// ErrProactiveRateLimited 表示主动开聊命中冷却间隔、每小时或每日上限。
	ErrProactiveRateLimited = errors.New("主动开聊超过频控限制")
	// ErrProactiveRiskBlocked 表示平台返回风控、会话失效或 4xx，账号已触发主动开聊熔断。
	ErrProactiveRiskBlocked = errors.New("账号主动开聊触发风控或会话失效熔断")
	// ErrSendRejected 表示请求已发往平台并被明确拒绝（如 4xx），需要计入主动开聊频控配额。
	ErrSendRejected = errors.New("平台明确拒绝发送消息")
	// ErrProactiveSellerNotFound 表示商品详情接口未返回有效的卖家标识。
	ErrProactiveSellerNotFound = errors.New("未获取到商品卖家标识")
	// ErrProactiveSellerLookup 表示按需读取商品卖家标识失败。
	ErrProactiveSellerLookup = errors.New("读取商品卖家标识失败")
	// ErrProactiveSessionCreate 表示新建闲鱼聊天会话失败。
	ErrProactiveSessionCreate = errors.New("创建闲鱼聊天会话失败")
	// ErrProactiveRecordNotFound 表示幂等查询未找到对应主动开聊记录。
	ErrProactiveRecordNotFound = errors.New("主动开聊记录不存在")
)

const (
	// ProactiveStatusReserved 表示已占用配额但尚未确认发信结果。
	ProactiveStatusReserved = "reserved"
	// ProactiveStatusSent 表示已通过新建会话成功发送首条消息。
	ProactiveStatusSent = "sent"
	// ProactiveStatusReused 表示命中本地已有会话并成功发送首条消息。
	ProactiveStatusReused = "reused"
	// ProactiveStatusBlockedRisk 表示因风控、会话失效或 4xx 熔断。
	ProactiveStatusBlockedRisk = "blocked_risk"
	// ProactiveStatusFailed 表示发送或建会明确失败。
	ProactiveStatusFailed = "failed"
	// ProactiveStatusUncertain 表示请求可能已到达平台但结果不确定。
	ProactiveStatusUncertain = "uncertain"
	// ProactiveErrorPlatformRejected 标记请求已到达平台并被明确拒绝（如 4xx），计入频控配额。
	ProactiveErrorPlatformRejected = "platform_rejected"
)

// SellerItemDetailReader 是主动开聊按需读取商品卖家 ID 的最小平台端口。
// 实现方必须走账号级 MTOP 节流，不得泄露凭证到日志或错误。
type SellerItemDetailReader interface {
	// FetchSellerID 按账号和商品标识单次读取卖家平台标识。
	FetchSellerID(ctx context.Context, accountID, itemID string) (string, error)
}

// ExistingSessionFinder 定义主动开聊复用本地已有会话的最小查询端口。
type ExistingSessionFinder interface {
	// FindExistingSessionByPeerAndItem 查询当前用户账号下与目标卖家和商品匹配的已有会话；未命中返回 ErrProactiveRecordNotFound。
	FindExistingSessionByPeerAndItem(ctx context.Context, userID int64, accountID, peerUserID, itemID string) (Session, bool, error)
}

// SelfPlatformUserReader 是获取当前执行账号自身平台用户 ID 的可选最小端口，仅用于防自聊和记录买家身份。
type SelfPlatformUserReader interface {
	// ReadSelfPlatformUserID 返回执行账号自身的非敏感平台用户标识（不含 Cookie/Token）。
	ReadSelfPlatformUserID(ctx context.Context, accountID string) (string, error)
}

// SessionCreator 定义向闲鱼平台新建主动聊天会话的可选端口。
// 生产环境在核实网页版「聊一聊/我想要」抓包协议前保持 nil，绝不编造未核实接口。
type SessionCreator interface {
	// CreateSession 为指定账号、商品和目标卖家创建新的闲鱼聊天会话并返回会话标识。
	CreateSession(ctx context.Context, accountID, itemID, sellerID string) (string, error)
}

// ProactiveBuyerSessionMarker 定义在发送主动开聊首条消息前持久化买家角色与人工接管模式的可选端口。
type ProactiveBuyerSessionMarker interface {
	// MarkProactiveBuyerSession 将给定会话的 account_role 设为 buyer、auto_reply_mode 设为 manual 并标记 proactive_outreach 来源。
	MarkProactiveBuyerSession(ctx context.Context, session Session) error
}

// ProactiveOutreachRecord 是主动开聊应用层返回的非敏感持久化摘要。
type ProactiveOutreachRecord struct {
	// ID 是数据库记录主键。
	ID int64
	// UserID 是发起请求的管理用户标识。
	UserID int64
	// AccountID 是执行主动开聊的账号标识。
	AccountID string
	// ItemID 是目标商品标识。
	ItemID string
	// SellerID 是目标卖家平台标识。
	SellerID string
	// ChatID 是复用或新建的会话标识。
	ChatID string
	// RequestKey 是调用方提供的幂等键。
	RequestKey string
	// Status 是当前记录状态。
	Status string
	// MessageKey 是本地外发消息幂等键。
	MessageKey string
	// ErrorKind 是非敏感错误分类标识。
	ErrorKind string
	// CreatedAtUnix 是记录创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是记录最后更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ProactiveOutreachReserveInput 是应用层向持久化层发起原子预留的输入。
type ProactiveOutreachReserveInput struct {
	// UserID 是管理用户标识。
	UserID int64
	// AccountID 是执行账号标识。
	AccountID string
	// ItemID 是目标商品标识。
	ItemID string
	// SellerID 是目标卖家标识。
	SellerID string
	// RequestKey 是调用方幂等键。
	RequestKey string
	// NowUnix 是当前时间戳（Unix 秒）。
	NowUnix int64
}

// ProactiveOutreachRiskBlockInput 是前置阶段命中风控时立即持久化账号熔断的输入。
type ProactiveOutreachRiskBlockInput struct {
	// UserID 是管理用户标识。
	UserID int64
	// AccountID 是触发风控的账号标识。
	AccountID string
	// ItemID 是目标商品标识。
	ItemID string
	// SellerID 是可选的目标卖家标识。
	SellerID string
	// RequestKey 是调用方幂等键。
	RequestKey string
	// ErrorKind 是非敏感的风控错误分类码。
	ErrorKind string
	// NowUnix 是当前时间戳（Unix 秒）。
	NowUnix int64
}

// ProactiveOutreachStore 定义主动开聊幂等预留、频控熔断与状态更新的最小持久化端口。
type ProactiveOutreachStore interface {
	// GetByRequestKey 按用户归属和幂等键读取既有记录；不存在时返回 ErrProactiveRecordNotFound。
	GetByRequestKey(ctx context.Context, userID int64, requestKey string) (ProactiveOutreachRecord, error)
	// CheckQuota 在调用任何平台接口前只读检查账号级风控熔断和冷却/小时/日限流。
	CheckQuota(ctx context.Context, accountID string, nowUnix int64) error
	// RecordRiskBlock 在详情等前置阶段触发风控时立刻写入 blocked_risk 熔断记录。
	RecordRiskBlock(ctx context.Context, input ProactiveOutreachRiskBlockInput) (ProactiveOutreachRecord, error)
	// Reserve 原子检查幂等、熔断、防重和频控后写入 reserved 占位；Existing=true 表示幂等命中。
	Reserve(ctx context.Context, input ProactiveOutreachReserveInput) (record ProactiveOutreachRecord, existing bool, err error)
	// UpdateStatus 更新主动开聊记录的终态、会话标识、外发消息幂等键和错误分类。
	UpdateStatus(ctx context.Context, id int64, status, chatID, messageKey, errorKind string, nowUnix int64) error
}

// ProactiveBlockClearer 定义管理员手动解除账号风控熔断的可选最小端口。
// 保持独立接口以避免破坏未实现该能力的历史测试桩。
type ProactiveBlockClearer interface {
	// ClearRiskBlock 仅清除指定账号处于 blocked_risk 状态的记录，返回受影响条数。
	ClearRiskBlock(ctx context.Context, accountID string, nowUnix int64) (int64, error)
}

// ProactiveRiskBlockAuditor 定义持久化记录管理员解除主动开聊熔断操作审计的可选最小端口。
type ProactiveRiskBlockAuditor interface {
	// AppendRiskBlockResetAudit 追加一条不含凭据的解除熔断操作审计记录。
	AppendRiskBlockResetAudit(ctx context.Context, operatorUserID int64, accountID string, clearedCount, nowUnix int64) error
}

// ProactiveRiskBlockAuditRecord 表示一条非敏感的管理员解除主动开聊熔断审计记录。
type ProactiveRiskBlockAuditRecord struct {
	// ID 是审计记录主键。
	ID int64
	// OperatorUserID 是执行解除操作的用户 ID。
	OperatorUserID int64
	// AccountID 是被解除熔断的执行账号标识。
	AccountID string
	// ClearedCount 是本次实际解除的 blocked_risk 记录条数。
	ClearedCount int64
	// CreatedAtUnix 是操作审计写入的 Unix 秒时间戳。
	CreatedAtUnix int64
}

// ProactiveRiskBlockAuditReader 定义按账号查询解除主动开聊熔断操作审计的可选最小端口。
type ProactiveRiskBlockAuditReader interface {
	// ListRiskBlockResetAudits 按时间倒序读取指定账号最近的解除熔断操作审计记录。
	ListRiskBlockResetAudits(ctx context.Context, accountID string, limit int) ([]ProactiveRiskBlockAuditRecord, error)
}

// ProactiveSellerPageReader 定义详情接口遇短暂限流时通过浏览器打开商品页提取卖家 ID 的可选端口。
type ProactiveSellerPageReader interface {
	// ReadSellerIDFromItemPage 在隔离浏览器上下文打开商品页并安全提取卖家数字 ID。
	ReadSellerIDFromItemPage(ctx context.Context, accountID, itemID string) (string, error)
}

// ProactiveChatConfig 聚合主动开聊所需的可选扩展端口与时钟。
type ProactiveChatConfig struct {
	// Store 是主动开聊幂等预留与频控仓储。
	Store ProactiveOutreachStore
	// SellerReader 是按需读取商品卖家 ID 的端口。
	SellerReader SellerItemDetailReader
	// SellerPageReader 是可选的浏览器商品页卖家 ID 回退读取端口，仅在详情遇短暂限流时触发。
	SellerPageReader ProactiveSellerPageReader
	// SelfUserReader 是可选的当前账号平台用户 ID 读取端口，用于禁止联系自己和写入 buyer_user_id。
	SelfUserReader SelfPlatformUserReader
	// ExistingSessions 是本地已有会话查重端口。
	ExistingSessions ExistingSessionFinder
	// SessionCreator 是新建闲鱼会话的可选端口；未核实抓包前允许为 nil。
	SessionCreator SessionCreator
	// Now 返回当前时间；为 nil 时使用 time.Now。
	Now func() time.Time
}

// StartProactiveChatInput 是发起一次主动开聊的应用层输入。
type StartProactiveChatInput struct {
	// UserID 是当前登录管理用户标识。
	UserID int64
	// AccountID 是执行开聊的本地账号标识。
	AccountID string
	// ItemID 是目标闲鱼商品标识。
	ItemID string
	// SellerID 是可选的目标卖家平台标识；为空时按需调用 ItemDetailReader 获取。
	SellerID string
	// RequestKey 是调用方提供的幂等键，用于防止重复发送。
	RequestKey string
	// Text 是首条问候或询价文本。
	Text string
}

// StartProactiveChatResult 是主动开聊用例的非敏感返回结果。
type StartProactiveChatResult struct {
	// Record 是对应的主动开聊审计记录。
	Record ProactiveOutreachRecord
	// Message 是已创建的本地外发消息；幂等重放或发信前失败时可能为空。
	Message *Message
	// Reused 表示是否复用了本地已有会话。
	Reused bool
	// IdempotentReplay 表示是否命中既有 request_key 幂等记录且未再次发信。
	IdempotentReplay bool
}

// WithProactiveChat 在聊天应用服务上挂载主动开聊扩展端口。
func WithProactiveChat(service *Service, cfg ProactiveChatConfig) *Service {
	if service == nil {
		return nil
	}
	// config 保存归一化后的主动开聊依赖快照。
	config := cfg
	if config.Now == nil {
		config.Now = time.Now
	}
	service.proactive = &config
	return service
}

// ProactiveChatAvailable 报告主动开聊底座（仓储与发送链）是否已就绪。
// SessionCreator 允许为 nil，此时仅可复用本地已有会话。
func (s *Service) ProactiveChatAvailable() bool {
	return s != nil && s.proactive != nil && s.proactive.Store != nil && s.SendingAvailable()
}

// normalizedProactiveInput 保存规范化后的主动开聊请求参数。
type normalizedProactiveInput struct {
	// userID 是发起请求的管理用户标识。
	userID int64
	// accountID 是执行账号标识。
	accountID string
	// itemID 是目标商品标识。
	itemID string
	// sellerID 是可选的目标卖家标识（已去除 @goofish 后缀）。
	sellerID string
	// requestKey 是请求幂等键。
	requestKey string
	// text 是首条问候或询价文本。
	text string
}

// validateProactiveChatInput 规范化并校验主动开聊请求参数。
func validateProactiveChatInput(input StartProactiveChatInput) (normalizedProactiveInput, error) {
	// normalized 是去除首尾空白和 @goofish 后缀后的输入副本。
	normalized := normalizedProactiveInput{
		userID:     input.UserID,
		accountID:  strings.TrimSpace(input.AccountID),
		itemID:     strings.TrimSpace(input.ItemID),
		sellerID:   normalizeGoofishID(input.SellerID),
		requestKey: strings.TrimSpace(input.RequestKey),
		text:       strings.TrimSpace(input.Text),
	}
	if normalized.userID <= 0 || normalized.accountID == "" || normalized.itemID == "" || normalized.requestKey == "" || normalized.text == "" {
		return normalizedProactiveInput{}, ErrProactiveInvalid
	}
	if len([]rune(normalized.accountID)) > 128 || len([]rune(normalized.itemID)) > 128 || len([]rune(normalized.sellerID)) > 128 ||
		len([]rune(normalized.requestKey)) > 128 || len([]rune(normalized.text)) > 2000 ||
		containsControl(normalized.accountID+normalized.itemID+normalized.sellerID+normalized.requestKey) {
		return normalizedProactiveInput{}, ErrProactiveInvalid
	}
	return normalized, nil
}

// resolveProactiveSellerAndSelf 获取账号自身平台 ID 并按需单次读取商品卖家标识；禁止联系自己，详情风控立即落库熔断。
func (s *Service) resolveProactiveSellerAndSelf(ctx context.Context, req normalizedProactiveInput) (sellerID, selfUserID string, blockedRecord *ProactiveOutreachRecord, err error) {
	// cfg 是已挂载的主动开聊依赖配置。
	cfg := s.proactive
	sellerID = req.sellerID
	if cfg.SelfUserReader != nil {
		// rawSelfID、selfErr 读取当前账号自身平台用户 ID；读取失败时仅留空，避免阻断既有正常流程。
		if rawSelfID, selfErr := cfg.SelfUserReader.ReadSelfPlatformUserID(ctx, req.accountID); selfErr == nil {
			selfUserID = normalizeGoofishID(rawSelfID)
		}
	}
	if selfUserID != "" && sellerID != "" && sellerID == selfUserID {
		return "", selfUserID, nil, ErrProactiveInvalid
	}
	if sellerID != "" {
		return sellerID, selfUserID, nil, nil
	}
	if cfg.SellerReader == nil {
		return "", selfUserID, nil, ErrProactiveSellerLookup
	}
	// fetchedSellerID、fetchErr 是按需单次调用 ItemDetailReader 的结果。
	fetchedSellerID, fetchErr := cfg.SellerReader.FetchSellerID(ctx, req.accountID, req.itemID)
	if fetchErr != nil {
		// block 只接收受控分类；未知风控按完整窗口处理。
		var block *ProactiveBlock
		if errors.As(fetchErr, &block) || errors.Is(fetchErr, ErrProactiveRiskBlocked) {
			if block == nil {
				block = &ProactiveBlock{Kind: "item_detail_risk_blocked", Seconds: 86400}
			}
			// 仅在详情明确返回短暂拥堵限流且装配了浏览器商品页回退时尝试解析卖家 ID。
			if block.Kind == "detail_busy" && cfg.SellerPageReader != nil {
				// pageSellerID、pageErr 保存浏览器回退解析商品页卖家 ID 的结果。
				pageSellerID, pageErr := cfg.SellerPageReader.ReadSellerIDFromItemPage(ctx, req.accountID, req.itemID)
				if pageErr == nil {
					sellerID = normalizeGoofishID(pageSellerID)
					if sellerID != "" {
						if selfUserID != "" && sellerID == selfUserID {
							return "", selfUserID, nil, ErrProactiveInvalid
						}
						return sellerID, selfUserID, nil, nil
					}
				} else {
					// 回退过程中若遇到真实风控或登录失效，升级为 24 小时 blocked_risk 熔断。
					var pageBlock *ProactiveBlock
					if errors.As(pageErr, &pageBlock) || errors.Is(pageErr, ErrProactiveRiskBlocked) {
						if pageBlock == nil {
							pageBlock = &ProactiveBlock{Kind: "risk_blocked", Seconds: 86400}
						}
						// escalated、saveErr 确认升级熔断已落库。
						escalated, saveErr := s.recordProactiveRiskBlock(ctx, req.userID, req.accountID, req.itemID, sellerID, req.requestKey, pageBlock.Kind)
						if saveErr != nil {
							return "", selfUserID, nil, ErrProactiveUnavailable
						}
						return "", selfUserID, &escalated, pageBlock
					}
				}
			}
			// blocked、saveErr 确认本次阻断已持久化，不在失败时伪造成功记录。
			blocked, saveErr := s.recordProactiveRiskBlock(ctx, req.userID, req.accountID, req.itemID, sellerID, req.requestKey, block.Kind)
			if saveErr != nil {
				return "", selfUserID, nil, ErrProactiveUnavailable
			}
			return "", selfUserID, &blocked, block
		}
		return "", selfUserID, nil, ErrProactiveSellerLookup
	}
	sellerID = normalizeGoofishID(fetchedSellerID)
	if sellerID == "" {
		return "", selfUserID, nil, ErrProactiveSellerNotFound
	}
	if selfUserID != "" && sellerID == selfUserID {
		return "", selfUserID, nil, ErrProactiveInvalid
	}
	return sellerID, selfUserID, nil, nil
}

// findReusableProactiveSession 查询并校验可复用的本地已有会话，排除我方作为卖家或对端不匹配的会话。
func (s *Service) findReusableProactiveSession(ctx context.Context, req normalizedProactiveInput, sellerID string) (Session, bool, error) {
	// cfg 是已挂载的主动开聊依赖配置。
	cfg := s.proactive
	if cfg.ExistingSessions == nil {
		return Session{}, false, nil
	}
	// existingSession、foundExisting、findErr 保存本地会话查询结果。
	existingSession, foundExisting, findErr := cfg.ExistingSessions.FindExistingSessionByPeerAndItem(ctx, req.userID, req.accountID, sellerID, req.itemID)
	if findErr != nil && !errors.Is(findErr, ErrProactiveRecordNotFound) {
		return Session{}, false, findErr
	}
	if !foundExisting || !isReusableProactiveSession(existingSession, sellerID) {
		return Session{}, false, nil
	}
	return existingSession, true, nil
}

// sendProactiveFirstMessage 复用或创建目标会话，调用 sendText 发送首条消息并回写主动开聊终态。
func (s *Service) sendProactiveFirstMessage(ctx context.Context, req normalizedProactiveInput, sellerID, selfUserID string, existingSession Session, foundExisting bool, reserved ProactiveOutreachRecord) (StartProactiveChatResult, error) {
	// targetSession 是待发送首条消息的目标会话摘要。
	var targetSession Session
	if foundExisting {
		targetSession = existingSession
		targetSession.AccountID = req.accountID
		targetSession.ChatID = normalizeGoofishID(targetSession.ChatID)
		targetSession.PeerUserID = sellerID
		if strings.TrimSpace(targetSession.ItemID) == "" {
			targetSession.ItemID = req.itemID
		}
	} else {
		// chatID、createErr 调用可选 SessionCreator 创建新会话。
		chatID, createErr := s.proactive.SessionCreator.CreateSession(ctx, req.accountID, req.itemID, sellerID)
		if createErr != nil {
			// failureStatus 与 errorKind 按是否风控/平台拒绝分类落库。
			failureStatus, errorKind := classifyProactiveFailure(createErr, "session_create_failed")
			if failureStatus == ProactiveStatusBlockedRisk {
				return s.persistProactiveBlock(ctx, reserved, "", "", false, errorKind)
			}
			s.updateProactiveStatus(ctx, reserved.ID, failureStatus, "", "", errorKind)
			return StartProactiveChatResult{Record: withProactiveStatus(reserved, failureStatus, "", "", errorKind)},
				fmt.Errorf("%w: %v", ErrProactiveSessionCreate, createErr)
		}
		chatID = normalizeGoofishID(chatID)
		if chatID == "" {
			s.updateProactiveStatus(ctx, reserved.ID, ProactiveStatusFailed, "", "", "session_create_empty")
			return StartProactiveChatResult{Record: withProactiveStatus(reserved, ProactiveStatusFailed, "", "", "session_create_empty")},
				ErrProactiveSessionCreate
		}
		// 显式写入买家角色和人工接管模式，确保首条消息与卖家回复落入同一会话且不会误触发卖家 AI 客服。
		targetSession = Session{
			AccountID: req.accountID, ChatID: chatID, PeerUserID: sellerID, ItemID: req.itemID,
		}
	}
	// 不论复用旧会话还是刚建会话，统一写入买家角色、人工接管模式与 proactive_outreach 来源，
	// 避免会话列表同步或入站消息落库时因 role_item_id 不一致把角色重置为 unknown。
	targetSession.AccountRole = "buyer"
	targetSession.BuyerUserID = selfUserID
	targetSession.SellerUserID = sellerID
	targetSession.RoleItemID = req.itemID
	targetSession.RoleSource = "proactive_outreach"
	targetSession.AutoReplyMode = "manual"
	// marker 是支持主动开聊买家角色持久化的仓储能力；supported 表示当前仓储实现了该可选接口。
	if marker, supported := s.repository.(ProactiveBuyerSessionMarker); supported {
		// 持久化失败不盲目发送，避免空间中会话以错误角色进入后续自动回复。
		if markErr := marker.MarkProactiveBuyerSession(ctx, targetSession); markErr != nil {
			s.updateProactiveStatus(ctx, reserved.ID, ProactiveStatusFailed, targetSession.ChatID, "", "session_role_save_failed")
			return StartProactiveChatResult{Record: withProactiveStatus(reserved, ProactiveStatusFailed, targetSession.ChatID, "", "session_role_save_failed")}, ErrSessionUnavailable
		}
	}
	// successStatus 区分复用已有会话与新建会话成功。
	successStatus := ProactiveStatusSent
	if foundExisting {
		successStatus = ProactiveStatusReused
	}
	// sentMsg、sendErr 复用现有 sendText 链路（不写入买家自动回复 AI 上下文）。
	sentMsg, sendErr := s.sendText(ctx, OutgoingInput{Session: targetSession, Text: req.text}, false)
	// msgKey 提取已创建的本地外发消息幂等键。
	msgKey := ""
	if sentMsg != nil {
		msgKey = sentMsg.MessageKey
	}
	if sendErr != nil {
		return s.handleProactiveSendFailure(ctx, reserved, targetSession.ChatID, msgKey, successStatus, foundExisting, sentMsg, sendErr)
	}
	s.updateProactiveStatus(ctx, reserved.ID, successStatus, targetSession.ChatID, msgKey, "")
	return StartProactiveChatResult{
		Record:  withProactiveStatus(reserved, successStatus, targetSession.ChatID, msgKey, ""),
		Message: sentMsg, Reused: foundExisting,
	}, nil
}

// handleProactiveSendFailure 根据发送错误分类收口记录终态，并保留已创建会话标识以便续聊核对。
func (s *Service) handleProactiveSendFailure(ctx context.Context, reserved ProactiveOutreachRecord, chatID, msgKey, successStatus string, foundExisting bool, sentMsg *Message, sendErr error) (StartProactiveChatResult, error) {
	if errors.Is(sendErr, ErrStatusSave) {
		// 远端平台已确认投递成功，本地状态收口失败仍记为 sent/reused 防止重复发信。
		s.updateProactiveStatus(ctx, reserved.ID, successStatus, chatID, msgKey, "status_save_failed")
		return StartProactiveChatResult{
			Record:  withProactiveStatus(reserved, successStatus, chatID, msgKey, "status_save_failed"),
			Message: sentMsg, Reused: foundExisting,
		}, sendErr
	}
	if errors.Is(sendErr, ErrSendUncertain) {
		s.updateProactiveStatus(ctx, reserved.ID, ProactiveStatusUncertain, chatID, msgKey, "send_uncertain")
		return StartProactiveChatResult{
			Record:  withProactiveStatus(reserved, ProactiveStatusUncertain, chatID, msgKey, "send_uncertain"),
			Message: sentMsg, Reused: foundExisting,
		}, sendErr
	}
	// failureStatus 与 errorKind 决定是否触发账号级熔断或计入频控配额。
	failureStatus, errorKind := classifyProactiveFailure(sendErr, "send_failed")
	if failureStatus == ProactiveStatusBlockedRisk {
		return s.persistProactiveBlock(ctx, reserved, chatID, msgKey, foundExisting, errorKind)
	}
	s.updateProactiveStatus(ctx, reserved.ID, failureStatus, chatID, msgKey, errorKind)
	return StartProactiveChatResult{
		Record:  withProactiveStatus(reserved, failureStatus, chatID, msgKey, errorKind),
		Message: sentMsg, Reused: foundExisting,
	}, sendErr
}

// StartProactiveChat 执行一次受频控、幂等与熔断保护的主动开聊。
// 流程：校验参数与归属 → 幂等键查重 → 前置熔断与频控检查 → 解析卖家并防自聊 → 查本地已有会话 →
// 若未命中且无 SessionCreator 则直接返回 503 且不占配额 → 原子预留配额 → 复用或建会 → 复用 sendText 发信 → 回写终态。
func (s *Service) StartProactiveChat(ctx context.Context, input StartProactiveChatInput) (StartProactiveChatResult, error) {
	// req、validErr 规范化并校验请求参数。
	req, validErr := validateProactiveChatInput(input)
	if validErr != nil {
		return StartProactiveChatResult{}, validErr
	}
	if !s.ProactiveChatAvailable() {
		return StartProactiveChatResult{}, ErrProactiveUnavailable
	}
	// owned、ownershipErr 验证当前用户是否拥有指定执行账号。
	owned, ownershipErr := s.OwnsAccount(ctx, req.userID, req.accountID)
	if ownershipErr != nil {
		return StartProactiveChatResult{}, ownershipErr
	}
	if !owned {
		return StartProactiveChatResult{}, ErrProactiveForbidden
	}
	// cfg 是已挂载的主动开聊依赖配置。
	cfg := s.proactive
	// existingRecord、getErr 先行检查 request_key 幂等，避免重复读取平台商品详情。
	existingRecord, getErr := cfg.Store.GetByRequestKey(ctx, req.userID, req.requestKey)
	if getErr == nil {
		if existingRecord.Status == ProactiveStatusBlockedRisk {
			if existingRecord.AccountID != req.accountID || existingRecord.ItemID != req.itemID {
				return StartProactiveChatResult{}, ErrProactiveInvalid
			}
			// blockErr 按当前时间重算剩余阻断，过期的失败键也不能当作发送成功。
			if blockErr := cfg.Store.CheckQuota(ctx, req.accountID, cfg.Now().UTC().Unix()); blockErr != nil {
				return StartProactiveChatResult{Record: existingRecord}, blockErr
			}
			return StartProactiveChatResult{}, ErrProactiveDuplicate
		}
		return StartProactiveChatResult{
			Record:           existingRecord,
			Reused:           existingRecord.Status == ProactiveStatusReused,
			IdempotentReplay: true,
		}, nil
	}
	if !errors.Is(getErr, ErrProactiveRecordNotFound) {
		return StartProactiveChatResult{}, getErr
	}
	// nowUnix 是本次前置检查与预留共用的 Unix 秒时间戳。
	nowUnix := cfg.Now().UTC().Unix()
	// 在调用任何平台接口之前先查账号级熔断与频控，避免限流或熔断期内继续打闲鱼详情接口。
	if quotaErr := cfg.Store.CheckQuota(ctx, req.accountID, nowUnix); quotaErr != nil {
		return StartProactiveChatResult{}, quotaErr
	}
	// sellerID、selfUserID、blockedRecord、resolveErr 解析卖家 ID、防自聊并在详情风控时落库熔断。
	sellerID, selfUserID, blockedRecord, resolveErr := s.resolveProactiveSellerAndSelf(ctx, req)
	if resolveErr != nil {
		if blockedRecord != nil {
			return StartProactiveChatResult{Record: *blockedRecord}, resolveErr
		}
		return StartProactiveChatResult{}, resolveErr
	}
	// existingSession、foundExisting、findErr 查找可复用的本地已有会话。
	existingSession, foundExisting, findErr := s.findReusableProactiveSession(ctx, req, sellerID)
	if findErr != nil {
		return StartProactiveChatResult{}, findErr
	}
	// 未命中已有会话且没有真实 SessionCreator 时立即返回不可用，绝不占用频控配额。
	if !foundExisting && cfg.SessionCreator == nil {
		return StartProactiveChatResult{}, ErrSessionCreatorUnavailable
	}
	// reserveNowUnix 在完成卖家解析（可能含较慢的浏览器回退）后重新采集，避免冷却起点偏早。
	reserveNowUnix := cfg.Now().UTC().Unix()
	// reserved、replay、reserveErr 在单个事务内校验熔断、防重、冷却及小时/日上限并写入 reserved 占位。
	reserved, replay, reserveErr := cfg.Store.Reserve(ctx, ProactiveOutreachReserveInput{
		UserID: req.userID, AccountID: req.accountID, ItemID: req.itemID, SellerID: sellerID,
		RequestKey: req.requestKey, NowUnix: reserveNowUnix,
	})
	if reserveErr != nil {
		return StartProactiveChatResult{}, reserveErr
	}
	if replay {
		return StartProactiveChatResult{
			Record:           reserved,
			Reused:           reserved.Status == ProactiveStatusReused,
			IdempotentReplay: true,
		}, nil
	}
	return s.sendProactiveFirstMessage(ctx, req, sellerID, selfUserID, existingSession, foundExisting, reserved)
}

// normalizeGoofishID 大小写不敏感地去除平台标识首尾空白及 @goofish 后缀，防止会话与去重键拆分。
func normalizeGoofishID(raw string) string {
	// trimmed 是去除首尾空白后的原始标识。
	trimmed := strings.TrimSpace(raw)
	if strings.HasSuffix(strings.ToLower(trimmed), "@goofish") {
		return strings.TrimSpace(trimmed[:len(trimmed)-len("@goofish")])
	}
	return trimmed
}

// isReusableProactiveSession 校验本地候选会话未误标为我方卖家会话，且对端卖家标识严格等于目标卖家。
func isReusableProactiveSession(session Session, targetSellerID string) bool {
	if normalizeGoofishID(session.ChatID) == "" {
		return false
	}
	if strings.TrimSpace(session.AccountRole) == "seller" {
		return false
	}
	// normTarget 是归一化后的目标卖家标识。
	normTarget := normalizeGoofishID(targetSellerID)
	if normTarget == "" {
		return false
	}
	// candidateSeller 是候选会话中明确记录的卖家标识，缺失时才回退至历史对端列。
	candidateSeller := normalizeGoofishID(session.SellerUserID)
	if candidateSeller == "" {
		candidateSeller = normalizeGoofishID(session.PeerUserID)
	}
	return candidateSeller == normTarget
}

// recordProactiveRiskBlock 在独立有界上下文内写入前置阶段的风控熔断记录，并返回落库后的摘要。
func (s *Service) recordProactiveRiskBlock(ctx context.Context, userID int64, accountID, itemID, sellerID, requestKey, errorKind string) (ProactiveOutreachRecord, error) {
	// statusCtx、cancel 为熔断落库提供独立五秒窗口。
	statusCtx, cancel := outgoingStatusContext(ctx)
	defer cancel()
	// nowUnix 是熔断记录写入时间戳（Unix 秒）。
	nowUnix := s.proactive.Now().UTC().Unix()
	return s.proactive.Store.RecordRiskBlock(statusCtx, ProactiveOutreachRiskBlockInput{
		UserID: userID, AccountID: accountID, ItemID: itemID, SellerID: sellerID,
		RequestKey: requestKey, ErrorKind: errorKind, NowUnix: nowUnix,
	})

}

// persistProactiveBlock 仅在建会或首发阻断写入成功后返回完整冷却时间，写入失败仍保留会话供人工核对。
func (s *Service) persistProactiveBlock(ctx context.Context, reserved ProactiveOutreachRecord, chatID, messageKey string, reused bool, kind string) (StartProactiveChatResult, error) {
	// statusCtx、cancel 将阻断写入与请求取消解耦，限制数据库等待时间。
	statusCtx, cancel := outgoingStatusContext(ctx)
	defer cancel()
	// result 初始状态仍为预留，未确认持久化之前不能宣称账号已熔断。
	result := StartProactiveChatResult{Record: reserved, Reused: reused}
	result.Record.ChatID = normalizeGoofishID(chatID)
	// saveErr 表示平台已拒绝但本地未能记录阻断。
	if saveErr := s.proactive.Store.UpdateStatus(statusCtx, reserved.ID, ProactiveStatusBlockedRisk, result.Record.ChatID, messageKey, kind, s.proactive.Now().UTC().Unix()); saveErr != nil {
		return result, ErrProactiveUnavailable
	}
	result.Record = withProactiveStatus(result.Record, ProactiveStatusBlockedRisk, "", messageKey, kind)
	return result, &ProactiveBlock{Kind: kind, Seconds: 86400}
}

// updateProactiveStatus 在有界上下文内回写主动开聊记录状态，避免请求取消后卡死在 reserved。
func (s *Service) updateProactiveStatus(ctx context.Context, id int64, status, chatID, messageKey, errorKind string) {
	if s == nil || s.proactive == nil || s.proactive.Store == nil {
		return
	}
	// statusCtx、cancel 为状态落库提供独立五秒窗口。
	statusCtx, cancel := outgoingStatusContext(ctx)
	defer cancel()
	_ = s.proactive.Store.UpdateStatus(statusCtx, id, status, normalizeGoofishID(chatID), messageKey, errorKind, s.proactive.Now().UTC().Unix())
}

// classifyProactiveFailure 将风控/会话失效归类为 blocked_risk，将平台明确拒绝归类为计入频控的 platform_rejected。
func classifyProactiveFailure(err error, defaultKind string) (string, string) {
	if errors.Is(err, ErrProactiveRiskBlocked) {
		// block 只保留已知登录失效分类，其他错误一律不透传外部内容。
		var block *ProactiveBlock
		if errors.As(err, &block) && block.Kind == "session_expired" {
			return ProactiveStatusBlockedRisk, "session_expired"
		}
		return ProactiveStatusBlockedRisk, "risk_blocked"
	}
	if errors.Is(err, ErrSendRejected) {
		return ProactiveStatusFailed, ProactiveErrorPlatformRejected
	}
	if errors.Is(err, ErrOffline) {
		return ProactiveStatusFailed, "account_offline"
	}
	return ProactiveStatusFailed, defaultKind
}

// withProactiveStatus 返回更新状态字段后的记录副本，供应用层直接向传输层返回。
func withProactiveStatus(record ProactiveOutreachRecord, status, chatID, messageKey, errorKind string) ProactiveOutreachRecord {
	record.Status = status
	if chatID != "" {
		record.ChatID = chatID
	}
	if messageKey != "" {
		record.MessageKey = messageKey
	}
	record.ErrorKind = errorKind
	return record
}

// ClearProactiveRiskBlock 供管理员显式解除指定账号的 blocked_risk 熔断，保留正常外联与配额记录。
func (s *Service) ClearProactiveRiskBlock(ctx context.Context, accountID string) (int64, error) {
	// trimmedAccount 是去除首尾空白后的目标执行账号标识。
	trimmedAccount := strings.TrimSpace(accountID)
	if trimmedAccount == "" {
		return 0, ErrProactiveInvalid
	}
	if s == nil || s.proactive == nil || s.proactive.Store == nil {
		return 0, ErrProactiveUnavailable
	}
	// clearer 是支持管理员解除熔断的可选仓储端口；supported 表示当前实现已提供该能力。
	clearer, supported := s.proactive.Store.(ProactiveBlockClearer)
	if !supported {
		return 0, ErrProactiveUnavailable
	}
	// statusCtx、cancel 为解除熔断写库提供独立五秒窗口。
	statusCtx, cancel := outgoingStatusContext(ctx)
	defer cancel()
	// nowUnix 是解除熔断操作的时间戳（Unix 秒）。
	nowUnix := s.proactive.Now().UTC().Unix()
	return clearer.ClearRiskBlock(statusCtx, trimmedAccount, nowUnix)
}

// RecordProactiveRiskBlockResetAudit 将管理员解除主动开聊熔断的操作追加到持久化审计表；底层未实现审计端口时返回 ErrProactiveUnavailable。
func (s *Service) RecordProactiveRiskBlockResetAudit(ctx context.Context, operatorUserID int64, accountID string, clearedCount int64) error {
	// trimmedAccount 是去除首尾空白后的目标执行账号标识。
	trimmedAccount := strings.TrimSpace(accountID)
	if trimmedAccount == "" {
		return ErrProactiveInvalid
	}
	if s == nil || s.proactive == nil || s.proactive.Store == nil {
		return ErrProactiveUnavailable
	}
	// auditor 是支持写入操作审计的可选仓储端口；supported 表示当前实现已提供该能力。
	auditor, supported := s.proactive.Store.(ProactiveRiskBlockAuditor)
	if !supported {
		return ErrProactiveUnavailable
	}
	// statusCtx、cancel 为审计写入提供独立五秒窗口。
	statusCtx, cancel := outgoingStatusContext(ctx)
	defer cancel()
	// nowUnix 是操作审计写入的时间戳（Unix 秒）。
	nowUnix := s.proactive.Now().UTC().Unix()
	return auditor.AppendRiskBlockResetAudit(statusCtx, operatorUserID, trimmedAccount, clearedCount, nowUnix)
}

// ListProactiveRiskBlockResetAudits 按时间倒序查询指定账号最近的解除主动开聊熔断审计记录。
func (s *Service) ListProactiveRiskBlockResetAudits(ctx context.Context, accountID string, limit int) ([]ProactiveRiskBlockAuditRecord, error) {
	// trimmedAccount 是去除首尾空白后的目标执行账号标识。
	trimmedAccount := strings.TrimSpace(accountID)
	if trimmedAccount == "" {
		return nil, ErrProactiveInvalid
	}
	if s == nil || s.proactive == nil || s.proactive.Store == nil {
		return nil, ErrProactiveUnavailable
	}
	// reader 是支持查询操作审计的可选仓储端口；supported 表示当前实现已提供该能力。
	reader, supported := s.proactive.Store.(ProactiveRiskBlockAuditReader)
	if !supported {
		return nil, ErrProactiveUnavailable
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	// statusCtx、cancel 为审计查询提供独立五秒窗口。
	statusCtx, cancel := outgoingStatusContext(ctx)
	defer cancel()
	return reader.ListRiskBlockResetAudits(statusCtx, trimmedAccount, limit)
}
