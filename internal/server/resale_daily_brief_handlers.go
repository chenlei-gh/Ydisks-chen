package server

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleDailyBriefPortMissingMessage 是简报端口未装配或应用层返回未识别错误时对外返回的固定文案。
// 简报只读本地事实、零平台请求，端口缺失属于本地装配问题，落 500 而不是 502；
// 底层报错可能带出表名、连接串或模型响应片段，一律不回显 err.Error()。
const resaleDailyBriefPortMissingMessage = "简报服务暂不可用"

// resaleAdvancedModelsPortMissingMessage 是进阶模型端口未装配或应用层返回未识别错误时对外返回的固定文案。
// 进阶模型同样只读本地 DB，端口缺失落 500；底层报错一律不回显。
const resaleAdvancedModelsPortMissingMessage = "进阶模型查询暂不可用"

// resaleDailyBriefRunInProgressMessage 是同一用户并发触发简报生成时对外返回的固定文案。
// 进程内单飞锁拒绝重入，调用方稍后重试即可，落 409。
const resaleDailyBriefRunInProgressMessage = "已有简报任务正在生成，请稍后再试"

// resaleDailyBriefMalformedBodyMessage 是简报端点请求体无法解析时对外返回的固定文案。
// 解码失败的底层文本可能包含调用方提交的原始片段与内部解码器细节，一律不回显。
const resaleDailyBriefMalformedBodyMessage = "请求体格式不正确"

// resaleDailyBriefSettingsIncompleteMessage 是设置请求体缺少 enabled 或 time 时对外返回的固定文案。
// 两个字段必须同时显式提供：缺省任意一个都会让「关闭」与「未修改」无法区分。
const resaleDailyBriefSettingsIncompleteMessage = "必须同时提供 enabled 与 time"

// resaleDailyBriefInvalidTimeMessage 是推送时间不是严格 HH:MM 时对外返回的固定文案。
// 传输层先做一次形状预检，应用层再做同一口径的复核，两层都返回 400。
const resaleDailyBriefInvalidTimeMessage = "简报时间须为 HH:MM 格式（00:00-23:59）"

// resaleDailyBriefInvalidLimitMessage 是运行列表 limit 不在 1 到 50 时对外返回的固定文案。
const resaleDailyBriefInvalidLimitMessage = "limit 须为 1 到 50 的整数"

// resaleDailyBriefInvalidKeywordMessage 是 BOCPD 关键词为空或超过 60 个字符时对外返回的固定文案。
// 不回显调用方原始输入，避免把超长脏文本反射进响应。
const resaleDailyBriefInvalidKeywordMessage = "keyword 须为 1 到 60 个字符"

// resaleDailyBriefInvalidMinDropMessage 是 BOCPD 最小跌幅门限不在 500 到 5000 时对外返回的固定文案。
const resaleDailyBriefInvalidMinDropMessage = "min_drop_bps 须为 500 到 5000 的整数"

// 简报参数的缺省值与边界：与应用层常量同口径，传输层在触碰端口前先拦截越界值。
const (
	// resaleDailyBriefDefaultLimit 是运行列表缺省返回条数。
	resaleDailyBriefDefaultLimit = 20
	// resaleDailyBriefMinLimit 是运行列表单次最小返回条数。
	resaleDailyBriefMinLimit = 1
	// resaleDailyBriefMaxLimit 是运行列表单次最大返回条数。
	resaleDailyBriefMaxLimit = 50
	// resaleDailyBriefDefaultMinDropBps 是 BOCPD 缺省最小跌幅门限（1500 bps = 15%）。
	resaleDailyBriefDefaultMinDropBps = 1500
	// resaleDailyBriefMinAllowedDropBps 是 BOCPD 允许的最小跌幅门限（500 bps = 5%）。
	resaleDailyBriefMinAllowedDropBps = 500
	// resaleDailyBriefMaxAllowedDropBps 是 BOCPD 允许的最大跌幅门限（5000 bps = 50%）。
	resaleDailyBriefMaxAllowedDropBps = 5000
	// resaleDailyBriefMaxKeywordRunes 是 BOCPD 关键词允许的最大 Unicode 字符数。
	resaleDailyBriefMaxKeywordRunes = 60
)

// resaleDailyBriefTimePattern 锁定推送时间的合法形状：两位小时（00-23）冒号两位分钟（00-59）。
// 刻意不接受单位数小时、24:00、秒与秒以外的任何后缀；它是传输层预检，应用层会按同一口径复核。
var resaleDailyBriefTimePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// parseResaleDailyBriefLimit 解析运行列表的 limit 查询参数。
// raw 是 TrimSpace 后的查询串原值；空串返回缺省 20，非整数或越界返回 ok=false。
// 返回值依次是解析后的条数与是否合法。
func parseResaleDailyBriefLimit(raw string) (int, bool) {
	if raw == "" {
		return resaleDailyBriefDefaultLimit, true
	}
	// limit、parseErr 分别是十进制解析结果与解析失败原因。
	limit, parseErr := strconv.Atoi(raw)
	if parseErr != nil || limit < resaleDailyBriefMinLimit || limit > resaleDailyBriefMaxLimit {
		return 0, false
	}
	return limit, true
}

// parseResaleDailyBriefMinDropBps 解析 BOCPD 的 min_drop_bps 查询参数。
// raw 是 TrimSpace 后的查询串原值；空串返回缺省 1500，非整数或越界返回 ok=false。
// 返回值依次是解析后的门限与是否合法。
func parseResaleDailyBriefMinDropBps(raw string) (int, bool) {
	if raw == "" {
		return resaleDailyBriefDefaultMinDropBps, true
	}
	// minDropBps、parseErr 分别是十进制解析结果与解析失败原因。
	minDropBps, parseErr := strconv.Atoi(raw)
	if parseErr != nil || minDropBps < resaleDailyBriefMinAllowedDropBps || minDropBps > resaleDailyBriefMaxAllowedDropBps {
		return 0, false
	}
	return minDropBps, true
}

// writeResaleDailyBriefError 把简报端点的应用错误映射为统一错误信封。
// 映射口径：应用层校验失败 400（Message 是面向用户的文案，可直接展示）；
// 并发生成冲突 409；其余一律 500 固定文案，底层报错绝不外泄。
// w 与 r 用于写出响应；err 是应用层返回的失败原因。
func writeResaleDailyBriefError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因；指针类型配合 errors.As 提取。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrDailyBriefRunInProgress):
		writeErrRequest(w, r, http.StatusConflict, resaleDailyBriefRunInProgressMessage)
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDailyBriefPortMissingMessage)
	}
}

// writeResaleAdvancedModelsError 把进阶模型端点的应用错误映射为统一错误信封。
// 映射口径与简报一致：校验失败 400、并发生成冲突 409、其余 500 固定文案且绝不回显底层报错。
// w 与 r 用于写出响应；err 是应用层返回的失败原因。
func writeResaleAdvancedModelsError(w http.ResponseWriter, r *http.Request, err error) {
	// validation 保存可直接展示给用户的校验失败原因；指针类型配合 errors.As 提取。
	var validation *resaleapp.ValidationError
	switch {
	case errors.As(err, &validation):
		writeErrRequest(w, r, http.StatusBadRequest, validation.Message)
	case errors.Is(err, resaleapp.ErrDailyBriefRunInProgress):
		writeErrRequest(w, r, http.StatusConflict, resaleDailyBriefRunInProgressMessage)
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, resaleAdvancedModelsPortMissingMessage)
	}
}

// getResaleDailyBriefSettings 读取当前用户的每日简报开关与推送时间。
// 处理顺序固定为：取会话用户 → 端口判空 → 读取设置；未登录 401 必须先于任何端口调用。
func (s *Server) getResaleDailyBriefSettings(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；设置按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 是组合根交付的简报窄端口；能力未接入时落 500 而不是 panic。
	port := s.resaleDailyBriefApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDailyBriefPortMissingMessage)
		return
	}
	// settings、readErr 保存开关与时间设置及读取失败原因。
	settings, readErr := port.GetDailyBriefSettings(r.Context(), userID)
	if readErr != nil {
		writeResaleDailyBriefError(w, r, readErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleDailyBriefSettingsResponse(settings))
}

// putResaleDailyBriefSettings 保存当前用户的每日简报开关与推送时间并返回最新设置视图。
// 处理顺序固定为：取会话用户 → 严格解码 → 字段齐全校验 → 时间形状预检 → 端口判空 → 写入；
// 空 body、未知字段、多段 JSON、缺字段与非法时间都在触碰端口前返回 400。
func (s *Server) putResaleDailyBriefSettings(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；设置写入绝不接收请求体里的归属字段。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// req 是严格解码后的设置写入请求；两个指针字段用于区分缺失与零值。
	var req ResaleDailyBriefSettingsRequestDTO
	// decodeErr 保存严格解码失败原因；空 body、未知字段与多段 JSON 都在这里被拒绝。
	if decodeErr := decodeResaleReconcileJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleDailyBriefMalformedBodyMessage)
		return
	}
	if req.Enabled == nil || req.Time == nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleDailyBriefSettingsIncompleteMessage)
		return
	}
	// normalizedTime 是 TrimSpace 后的目标时间；空白不影响语义，但形状必须是严格 HH:MM。
	normalizedTime := strings.TrimSpace(*req.Time)
	if !resaleDailyBriefTimePattern.MatchString(normalizedTime) {
		writeErrRequest(w, r, http.StatusBadRequest, resaleDailyBriefInvalidTimeMessage)
		return
	}
	// port 是组合根交付的简报窄端口；能力未接入时落 500。
	port := s.resaleDailyBriefApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDailyBriefPortMissingMessage)
		return
	}
	// settings、writeErr 保存写入后的最新设置视图与写入失败原因。
	settings, writeErr := port.UpdateDailyBriefSettings(r.Context(), userID, resaleapp.DailyBriefSettings{Enabled: *req.Enabled, Time: normalizedTime})
	if writeErr != nil {
		writeResaleDailyBriefError(w, r, writeErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleDailyBriefSettingsResponse(settings))
}

// listResaleDailyBriefRuns 按倒序返回当前用户最近的简报运行记录。
// 200 响应恒为非 nil 裸数组：无记录时输出 [] 而不是 null；limit 缺省 20，越界返回 400。
func (s *Server) listResaleDailyBriefRuns(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；运行记录按用户归属。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// limit、limitOK 分别是解析后的返回条数与是否合法；非法值在触碰端口前拦截。
	limit, limitOK := parseResaleDailyBriefLimit(strings.TrimSpace(r.URL.Query().Get("limit")))
	if !limitOK {
		writeErrRequest(w, r, http.StatusBadRequest, resaleDailyBriefInvalidLimitMessage)
		return
	}
	// port 是组合根交付的简报窄端口；能力未接入时落 500。
	port := s.resaleDailyBriefApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDailyBriefPortMissingMessage)
		return
	}
	// runs、listErr 保存运行记录切片与读取失败原因。
	runs, listErr := port.ListDailyBriefRuns(r.Context(), userID, limit)
	if listErr != nil {
		writeResaleDailyBriefError(w, r, listErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleDailyBriefRunResponses(runs))
}

// previewResaleDailyBrief 按当前事实计算一次只读预览，不写运行表也不发送通知。
// 请求体可省略：空 body、{} 与 {"use_ai":true} 均合法，未知字段与多段 JSON 返回 400。
func (s *Server) previewResaleDailyBrief(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；预览只读本人事实。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// req 是可选请求体解码后的预览请求；UseAI 缺省为 false。
	var req ResaleDailyBriefPreviewRequestDTO
	// decodeErr 保存可选请求体解码失败原因；非空内容走严格解码拒绝未知字段。
	if decodeErr := decodeResaleManagedOptionalJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleDailyBriefMalformedBodyMessage)
		return
	}
	// port 是组合根交付的简报窄端口；能力未接入时落 500。
	port := s.resaleDailyBriefApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDailyBriefPortMissingMessage)
		return
	}
	// result、previewErr 保存预览结果与应用层失败原因（含并发生成冲突）。
	result, previewErr := port.PreviewDailyBrief(r.Context(), userID, req.UseAI)
	if previewErr != nil {
		writeResaleDailyBriefError(w, r, previewErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleDailyBriefResultResponse(result))
}

// sendResaleDailyBrief 立即生成并持久化一次手动简报，落库成功后投递通知。
// 请求体只允许空 body 或 {}：任何未知字段返回 400，防止夹带 user_id 等参数影响发送目标。
func (s *Server) sendResaleDailyBrief(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；发送目标只取会话身份。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// req 是空对象守卫 DTO；它不声明任何字段，配合严格解码拒绝一切未知字段。
	var req ResaleDailyBriefEmptyRequestDTO
	// decodeErr 保存可选请求体解码失败原因。
	if decodeErr := decodeResaleManagedOptionalJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, resaleDailyBriefMalformedBodyMessage)
		return
	}
	// port 是组合根交付的简报窄端口；能力未接入时落 500。
	port := s.resaleDailyBriefApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleDailyBriefPortMissingMessage)
		return
	}
	// result、sendErr 保存生成结果与应用层失败原因（含并发生成冲突）。
	result, sendErr := port.SendDailyBrief(r.Context(), userID)
	if sendErr != nil {
		writeResaleDailyBriefError(w, r, sendErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleDailyBriefResultResponse(result))
}

// getResaleAdvancedModelsSnapshot 返回 JS 价差、MVT 流动性切换与分数凯利三模型的只读观察快照。
// 处理顺序固定为：取会话用户 → 端口判空 → 读取快照；本端点零平台请求、零写入。
func (s *Server) getResaleAdvancedModelsSnapshot(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；快照按用户归属。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// port 是组合根交付的进阶模型窄端口；能力未接入时落 500。
	port := s.resaleAdvancedModelsApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleAdvancedModelsPortMissingMessage)
		return
	}
	// snapshot、readErr 保存三模型快照与读取失败原因。
	snapshot, readErr := port.GetAdvancedModelsSnapshot(r.Context(), userID)
	if readErr != nil {
		writeResaleAdvancedModelsError(w, r, readErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleAdvancedModelsSnapshotResponse(snapshot))
}

// getResaleAdvancedModelsBocpd 返回指定关键词与跌幅门限下的 BOCPD 变点观察。
// keyword 必填且最多 60 个字符；min_drop_bps 缺省 1500、范围 500 到 5000；越界值在触碰端口前拦截。
func (s *Server) getResaleAdvancedModelsBocpd(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；观察结果按用户归属。
	userID, ok := resaleAssistanceUserID(w, r)
	if !ok {
		return
	}
	// keyword 是 TrimSpace 后的搜索关键词；空串或超过 60 个字符直接 400。
	keyword := strings.TrimSpace(r.URL.Query().Get("keyword"))
	if keyword == "" || utf8.RuneCountInString(keyword) > resaleDailyBriefMaxKeywordRunes {
		writeErrRequest(w, r, http.StatusBadRequest, resaleDailyBriefInvalidKeywordMessage)
		return
	}
	// minDropBps、dropOK 分别是解析后的最小跌幅门限与是否合法。
	minDropBps, dropOK := parseResaleDailyBriefMinDropBps(strings.TrimSpace(r.URL.Query().Get("min_drop_bps")))
	if !dropOK {
		writeErrRequest(w, r, http.StatusBadRequest, resaleDailyBriefInvalidMinDropMessage)
		return
	}
	// port 是组合根交付的进阶模型窄端口；能力未接入时落 500。
	port := s.resaleAdvancedModelsApplication()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, resaleAdvancedModelsPortMissingMessage)
		return
	}
	// observation、readErr 保存 BOCPD 观察结果与读取失败原因。
	observation, readErr := port.GetBOCPDObservation(r.Context(), userID, keyword, minDropBps)
	if readErr != nil {
		writeResaleAdvancedModelsError(w, r, readErr)
		return
	}
	writeJSON(w, http.StatusOK, toResaleBOCPDResponse(observation))
}
