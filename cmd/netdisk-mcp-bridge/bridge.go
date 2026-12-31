package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// errCircuitOpen 表示上游连续失败已触发熔断，在冷却期结束前拒绝继续调用外部 MCP。
var errCircuitOpen = errors.New("上游 MCP 处于熔断冷却中")

// tokenExpiringSoonWindow 是健康检查把有效 Token 标记为即将过期的剩余时间阈值。
const tokenExpiringSoonWindow = 7 * 24 * time.Hour

// shareCreator 定义桥接服务调用上游创建分享链的最小接口，便于单元测试注入假实现。
type shareCreator interface {
	// CreateShareLink 为指定白名单网盘路径创建分享链接并返回结构化结果。
	CreateShareLink(ctx context.Context, remotePath string) (shareResult, error)
}

// configurableShareCreator 是真实 MCP 客户端提供的条目参数扩展接口，旧测试桩与替代实现仍可只实现 shareCreator。
type configurableShareCreator interface {
	// CreateShareLinkWithOptions 使用商品条目覆盖的 fsid、pwd 与 period 创建分享链接。
	CreateShareLinkWithOptions(ctx context.Context, remotePath string, override ItemShareOverride) (shareResult, error)
}

// deliverRequest 对应主仓 internal/adapter/api_delivery_client.go 可注入的 POST JSON 字段。
type deliverRequest struct {
	// OrderID 是闲鱼订单稳定标识。
	OrderID string `json:"order_id"`
	// ItemID 是闲鱼商品稳定标识。
	ItemID string `json:"item_id"`
	// SpecValue 是订单规格值，用于匹配 "item_id:spec_value" 细粒度白名单。
	SpecValue string `json:"spec_value"`
	// IdempotencyKey 是主仓按发货单位生成的幂等键，同键重试必须返回同一条分享结果。
	IdempotencyKey string `json:"idempotency_key"`
}

// deliverResponse 是返回给主仓 type=api 卡券解析的 JSON 响应结构。
type deliverResponse struct {
	// Content 是推荐主仓 response_path 指向的发货文本。
	Content string `json:"content"`
	// ShareURL 是提取出的分享链接地址。
	ShareURL string `json:"share_url,omitempty"`
	// ExtractCode 是提取出的提取码。
	ExtractCode string `json:"extract_code,omitempty"`
	// IdempotentHit 表示本次结果是否命中幂等缓存而未再次请求上游 MCP。
	IdempotentHit bool `json:"idempotent_hit"`
}

// healthResponse 描述桥接存活、缓存、熔断与 Token 到期状态；不包含 Token、Cookie 或商品路径。
type healthResponse struct {
	// Status 固定为 ok，仅表示本地桥接进程可响应，不代表上游 Token 一定有效。
	Status string `json:"status"`
	// CachedCount 是当前已成功持久化或内存保存的幂等发货记录数。
	CachedCount int `json:"cached_count"`
	// CircuitOpen 表示当前是否因连续上游失败处于熔断冷却期。
	CircuitOpen bool `json:"circuit_open"`
	// TokenStatus 取 not_configured、valid、expiring_soon 或 expired。
	TokenStatus string `json:"token_status"`
	// TokenExpiresAt 是配置到期时刻的 RFC3339 UTC 表示，未配置时省略。
	TokenExpiresAt string `json:"token_expires_at,omitempty"`
	// TokenRemainingSeconds 是距离到期的整秒数，已过期时为负数，未配置时省略。
	TokenRemainingSeconds *int64 `json:"token_remaining_seconds,omitempty"`
	// TokenExpiringSoon 仅在 Token 仍有效且剩余时间不超过 7 天时为 true。
	TokenExpiringSoon bool `json:"token_expiring_soon"`
}

// cachedEntry 保存单个幂等键对应的成功分享记录。
type cachedEntry struct {
	// Result 保存已成功生成的分享结果。
	Result shareResult `json:"result"`
	// RemotePath 记录该次发货命中的网盘白名单路径。
	RemotePath string `json:"remote_path"`
	// CreatedAt 是首次创建记录的 RFC3339 UTC 时间戳。
	CreatedAt string `json:"created_at"`
}

// inflightCall 用于对同一幂等键的并发请求做去重合并，只允许首个请求穿透到上游 MCP。
type inflightCall struct {
	// done 在首个请求完成（成功或失败）后关闭以唤醒等待方。
	done chan struct{}
	// result 保存首个请求成功返回的分享结果。
	result shareResult
	// err 保存首个请求的错误结果。
	err error
}

// bridgeServer 承载本地 HTTP 桥接服务的鉴权、白名单路由、幂等缓存、节流与熔断。
type bridgeServer struct {
	// cfg 保存桥接服务的不可变运行配置。
	cfg Config
	// apiKey 保存可选的本机访问令牌（从环境变量读取）。
	apiKey string
	// creator 是上游 MCP 分享链创建器。
	creator shareCreator
	// now 返回当前时间，测试可替换为受控时钟。
	now func() time.Time
	// sleep 执行节流等待并响应上下文取消，测试可替换为无真实休眠的 stub。
	sleep func(ctx context.Context, d time.Duration) error

	// mu 保护 cache、inflight、lastCall、failures 与 openUntil 五个并发状态字段；外部 I/O 禁止持锁执行。
	mu sync.Mutex
	// cache 保存已成功完成的幂等键 -> 分享结果映射。
	cache map[string]cachedEntry
	// inflight 保存正在执行中的幂等键 -> 合并等待句柄。
	inflight map[string]*inflightCall
	// lastCall 记录上一次真正向 MCP 发起请求的起点时间。
	lastCall time.Time
	// failures 记录连续上游失败次数。
	failures int
	// openUntil 记录熔断器允许重新试探的最早时间。
	openUntil time.Time
}

// newBridgeServer 创建并初始化桥接服务实例；配置了 StateFile 时会加载既有幂等记录。
func newBridgeServer(cfg Config, apiKey string, creator shareCreator) (*bridgeServer, error) {
	// server 初始化并发状态表与默认时钟/等待函数。
	server := &bridgeServer{
		cfg:      cfg,
		apiKey:   apiKey,
		creator:  creator,
		now:      time.Now,
		sleep:    sleepWithContext,
		cache:    make(map[string]cachedEntry),
		inflight: make(map[string]*inflightCall),
	}
	if cfg.StateFile != "" {
		// loadErr 保存启动时恢复幂等状态文件的错误。
		if loadErr := server.loadStateFile(); loadErr != nil {
			return nil, loadErr
		}
	}
	return server, nil
}

// sleepWithContext 在指定时长内等待，若请求上下文提前取消则立即返回取消错误。
func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	// timer 是可被及时停止的定时器，防止取消路径泄漏。
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// loadStateFile 从配置的 JSON 文件恢复已成功发货的幂等缓存。
func (s *bridgeServer) loadStateFile() error {
	// rawBytes 保存持久化状态文件字节；文件尚不存在时视为空缓存。
	rawBytes, readErr := os.ReadFile(s.cfg.StateFile)
	if errors.Is(readErr, os.ErrNotExist) {
		return nil
	}
	if readErr != nil {
		return fmt.Errorf("读取幂等状态文件失败: %w", readErr)
	}
	if len(strings.TrimSpace(string(rawBytes))) == 0 {
		return nil
	}
	// loaded 保存从磁盘解码出的缓存快照。
	var loaded map[string]cachedEntry
	// unmarshalErr 保存幂等状态文件 JSON 解码错误。
	if unmarshalErr := json.Unmarshal(rawBytes, &loaded); unmarshalErr != nil {
		return fmt.Errorf("解析幂等状态文件失败: %w", unmarshalErr)
	}
	if loaded != nil {
		s.cache = loaded
	}
	return nil
}

// persistStateLocked 将缓存快照原子写入 StateFile；调用方必须已持有 s.mu。
func (s *bridgeServer) persistStateLocked() error {
	if s.cfg.StateFile == "" {
		return nil
	}
	// dir 是状态文件所在目录。
	dir := filepath.Dir(s.cfg.StateFile)
	// mkdirErr 保存创建状态文件父目录的错误。
	if mkdirErr := os.MkdirAll(dir, 0o700); mkdirErr != nil {
		return fmt.Errorf("创建状态文件目录失败: %w", mkdirErr)
	}
	// data 是格式化后的 JSON 快照字节。
	data, marshalErr := json.MarshalIndent(s.cache, "", "  ")
	if marshalErr != nil {
		return fmt.Errorf("序列化幂等状态失败: %w", marshalErr)
	}
	// tmpFile 是同目录临时文件，写入完成后原子替换原文件。
	tmpFile := s.cfg.StateFile + ".tmp"
	// writeErr 保存写入临时状态文件的错误。
	if writeErr := os.WriteFile(tmpFile, data, 0o600); writeErr != nil {
		return fmt.Errorf("写入临时状态文件失败: %w", writeErr)
	}
	// renameErr 保存原子替换状态文件的错误。
	if renameErr := os.Rename(tmpFile, s.cfg.StateFile); renameErr != nil {
		_ = os.Remove(tmpFile)
		return fmt.Errorf("替换状态文件失败: %w", renameErr)
	}
	return nil
}

// Handler 返回桥接服务的 HTTP 路由处理器。
func (s *bridgeServer) Handler() http.Handler {
	// mux 注册健康检查、上游连通性探测与动态发货接口。
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("POST /probe", s.handleProbe)
	mux.HandleFunc("POST /deliver", s.handleDeliver)
	return mux
}

// handleHealth 返回本机存活、熔断/缓存计数和脱敏 Token 到期状态，响应可供未认证本机探针读取。
func (s *bridgeServer) handleHealth(w http.ResponseWriter, _ *http.Request) {
	// currentNow 只读取一次测试或系统时钟，保证剩余秒数与状态使用同一时刻且不在锁内执行回调。
	currentNow := s.now()
	s.mu.Lock()
	// cachedCount 记录已缓存的幂等发货记录数。
	cachedCount := len(s.cache)
	// circuitOpen 表示当前是否处于熔断冷却期。
	circuitOpen := !s.openUntil.IsZero() && currentNow.Before(s.openUntil)
	s.mu.Unlock()
	// response 默认按未配置 Token 到期时间构造，其他健康字段与旧接口保持兼容。
	response := healthResponse{
		Status:      "ok",
		CachedCount: cachedCount,
		CircuitOpen: circuitOpen,
		TokenStatus: "not_configured",
	}
	if !s.cfg.tokenExpiresAt.IsZero() {
		// remainingSeconds 保存到期的整秒差值，过期后保留负数便于运维判断超时时长。
		remainingSeconds := int64(s.cfg.tokenExpiresAt.Sub(currentNow).Seconds())
		response.TokenExpiresAt = s.cfg.tokenExpiresAt.UTC().Format(time.RFC3339)
		response.TokenRemainingSeconds = &remainingSeconds
		response.TokenStatus = "valid"
		if !currentNow.Before(s.cfg.tokenExpiresAt) {
			response.TokenStatus = "expired"
		} else if remainingSeconds <= int64(tokenExpiringSoonWindow/time.Second) {
			response.TokenStatus = "expiring_soon"
			response.TokenExpiringSoon = true
		}
	}
	writeJSON(w, http.StatusOK, response)
}

// handleProbe 在鉴权通过后调用 user_info 与 get_quota，失败仅返回固定脱敏错误，绝不透传上游正文或认证信息。
func (s *bridgeServer) handleProbe(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "鉴权失败"})
		return
	}
	// prober、supported 保存真实客户端的可选探测能力与类型匹配结果。
	prober, supported := s.creator.(mcpProber)
	if !supported {
		writeJSON(w, http.StatusNotImplemented, probeResponse{Status: "unavailable", Error: "当前上游客户端不支持连通性探测"})
		return
	}
	// response、probeErr 保存两项上游检查的安全摘要与脱敏失败状态。
	response, probeErr := prober.Probe(r.Context())
	if probeErr != nil {
		writeJSON(w, http.StatusBadGateway, response)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// handleDeliver 校验鉴权、白名单映射并按幂等键获取或创建分享链接。
func (s *bridgeServer) handleDeliver(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "鉴权失败"})
		return
	}
	// req 保存解码后的发货请求参数。
	var req deliverRequest
	// decoder 严格读取单条受限长度的 JSON 请求体。
	decoder := json.NewDecoder(io.LimitReader(r.Body, defaultMaxBodyBytes))
	// decodeErr 保存发货请求 JSON 解码错误。
	if decodeErr := decoder.Decode(&req); decodeErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求 JSON 格式无效"})
		return
	}
	req.ItemID = strings.TrimSpace(req.ItemID)
	req.SpecValue = strings.TrimSpace(req.SpecValue)
	req.IdempotencyKey = strings.TrimSpace(req.IdempotencyKey)
	if req.IdempotencyKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 idempotency_key"})
		return
	}
	// remotePath、override、matched 保存白名单解析出的目标路径、条目分享参数及命中状态。
	remotePath, override, matched := s.resolveItemMapping(req.ItemID, req.SpecValue)
	if !matched {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "商品未在网盘白名单映射中"})
		return
	}
	// result、hit、callErr 保存幂等获取或上游创建的最终结果。
	result, hit, callErr := s.deliverIdempotent(r.Context(), req.IdempotencyKey, remotePath, override)
	if callErr != nil {
		// status 默认返回上游网关错误；熔断时返回 503 提示调用方转人工或稍后核查。
		status := http.StatusBadGateway
		if errors.Is(callErr, errCircuitOpen) {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, map[string]string{"error": callErr.Error()})
		return
	}
	writeJSON(w, http.StatusOK, deliverResponse{
		Content:       result.Content,
		ShareURL:      result.ShareURL,
		ExtractCode:   result.ExtractCode,
		IdempotentHit: hit,
	})
}

// authorized 使用常量时间比较校验可选的 Bearer 令牌，防止时序泄露。
func (s *bridgeServer) authorized(r *http.Request) bool {
	if s.apiKey == "" {
		return true
	}
	// header 是客户端携带的 Authorization 请求头原始值。
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	// expected 是期望的完整 Bearer 请求头值。
	expected := "Bearer " + s.apiKey
	return len(header) == len(expected) && subtle.ConstantTimeCompare([]byte(header), []byte(expected)) == 1
}

// resolveItemPath 保留原路径解析签名，优先按规格复合键匹配白名单，未命中时回退到商品键。
func (s *bridgeServer) resolveItemPath(itemID, specValue string) (string, bool) {
	// remotePath、matched 保存忽略条目覆盖参数后的路径解析结果。
	remotePath, _, matched := s.resolveItemMapping(itemID, specValue)
	return remotePath, matched
}

// resolveItemMapping 同时解析白名单路径与条目分享覆盖；规格级 override 优先于商品级默认值。
func (s *bridgeServer) resolveItemMapping(itemID, specValue string) (string, ItemShareOverride, bool) {
	if itemID == "" {
		return "", ItemShareOverride{}, false
	}
	// override 先继承商品级分享参数，规格级配置存在时再整体替换。
	override := s.cfg.ItemShareOverrides[itemID]
	if specValue != "" {
		// specKey 是带规格值的复合白名单键。
		specKey := itemID + ":" + specValue
		// specOverride、hasSpecOverride 保存规格级分享覆盖及其存在标记。
		if specOverride, hasSpecOverride := s.cfg.ItemShareOverrides[specKey]; hasSpecOverride {
			override = specOverride
		}
		// remotePath、pathMatched 保存复合规格键命中的网盘路径及命中标记。
		if remotePath, pathMatched := s.cfg.ItemPathMap[specKey]; pathMatched {
			return remotePath, override, true
		}
	}
	// remotePath、pathMatched 保存仅按商品 ID 匹配的默认映射结果。
	remotePath, pathMatched := s.cfg.ItemPathMap[itemID]
	return remotePath, override, pathMatched
}

// deliverIdempotent 先查幂等缓存与在途合并表，未命中时按节流/熔断调用一次上游；可选 override 仅取首项并保持旧调用签名兼容。
func (s *bridgeServer) deliverIdempotent(ctx context.Context, key, remotePath string, overrides ...ItemShareOverride) (shareResult, bool, error) {
	// override 保存当前发货使用的条目分享参数，缺省为空结构并继承全局配置。
	var override ItemShareOverride
	if len(overrides) > 0 {
		override = overrides[0]
	}
	s.mu.Lock()
	// entry、exists 保存幂等缓存中命中的历史记录及存在标记。
	if entry, exists := s.cache[key]; exists {
		s.mu.Unlock()
		return entry.Result, true, nil
	}
	// call、waiting 保存同键在途合并句柄及是否存在并发等待方。
	if call, waiting := s.inflight[key]; waiting {
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return shareResult{}, false, ctx.Err()
		case <-call.done:
			if call.err != nil {
				return shareResult{}, false, call.err
			}
			return call.result, true, nil
		}
	}
	// currentNow 是进入熔断和节流检查前的当前时刻。
	currentNow := s.now()
	if !s.openUntil.IsZero() && currentNow.Before(s.openUntil) {
		s.mu.Unlock()
		return shareResult{}, false, errCircuitOpen
	}
	// waitDuration 是为满足最小调用间隔需要等待的时间。
	waitDuration := time.Duration(0)
	if !s.lastCall.IsZero() {
		// elapsed 是距上次上游调用起点已经过的时间。
		elapsed := currentNow.Sub(s.lastCall)
		if elapsed < s.cfg.minInterval() {
			waitDuration = s.cfg.minInterval() - elapsed
		}
	}
	// inflight 是本请求注册的合并句柄，其他并发同键请求会等待它完成。
	inflight := &inflightCall{done: make(chan struct{})}
	s.inflight[key] = inflight
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.inflight, key)
		close(inflight.done)
		s.mu.Unlock()
	}()

	// waitErr 保存节流等待期间被上下文取消的错误。
	if waitErr := s.sleep(ctx, waitDuration); waitErr != nil {
		inflight.err = waitErr
		return shareResult{}, false, waitErr
	}

	s.mu.Lock()
	s.lastCall = s.now()
	s.mu.Unlock()

	// result 保存上游 MCP 创建分享链成功后的结构化结果。
	var result shareResult
	// callErr 保存目标解析、传输或分享工具执行产生的错误。
	var callErr error
	// configurable、hasOptions 保存客户端的条目参数扩展能力及类型匹配结果。
	if configurable, hasOptions := s.creator.(configurableShareCreator); hasOptions {
		result, callErr = configurable.CreateShareLinkWithOptions(ctx, remotePath, override)
	} else {
		result, callErr = s.creator.CreateShareLink(ctx, remotePath)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if callErr != nil {
		s.failures++
		if s.failures >= s.cfg.FailureThreshold {
			s.openUntil = s.now().Add(s.cfg.cooldownDuration())
		}
		inflight.err = callErr
		return shareResult{}, false, callErr
	}
	s.failures = 0
	s.openUntil = time.Time{}
	s.cache[key] = cachedEntry{
		Result:     result,
		RemotePath: remotePath,
		CreatedAt:  s.now().UTC().Format(time.RFC3339),
	}
	// persistErr 保存将成功分享结果写入状态文件的错误。
	if persistErr := s.persistStateLocked(); persistErr != nil {
		inflight.err = persistErr
		return shareResult{}, false, persistErr
	}
	inflight.result = result
	return result, false, nil
}

// writeJSON 向响应写入统一 JSON 头与状态码。
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
