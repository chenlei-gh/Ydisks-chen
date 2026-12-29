package server

import (
	"errors"
	"net/http"
	"strings"

	readinessapp "xianyu-go/internal/application/readiness"
)

// readinessMalformedBodyMessage 是请求体无法解析时对外返回的固定文案。
// 解码失败的底层文本可能包含调用方提交的原始片段与内部解码器细节，一律不回显。
const readinessMalformedBodyMessage = "请求格式错误"

// readinessUnauthorizedMessage 是请求缺少有效登录会话时对外返回的固定文案。
// 端口按用户归属，因此没有会话就等于没有业务身份；该分支必须先于任何端口调用与归属校验。
const readinessUnauthorizedMessage = "未登录或会话已失效，请重新登录"

// readinessInvalidRequestMessage 是自检或草拟参数不满足前置条件时对外返回的固定文案。
// 该分支保证零检查执行、零模型调用：参数无效时既不能跑深度检测，也不能让模型产生一次调用。
const readinessInvalidRequestMessage = "开卖就绪自检请求参数无效，请检查后重试"

// readinessUnknownActionKeyMessage 是显式深度检测请求含未登记动作键时对外返回的固定文案。
// 应用层在发现第一个未知动作键时整体拒绝且不执行任何检查，因此本文案必须明确告知本次没有消耗任何 token。
const readinessUnknownActionKeyMessage = "存在未登记的深度检测动作键，本次未执行任何检测"

// readinessForbiddenMessage 是当前用户无权执行自检或草拟时对外返回的固定文案。
// 权限拒绝与账号不存在必须分开：前者是身份问题，后者是目标问题，合并会让调用方无从判断该找谁处理。
const readinessForbiddenMessage = "无权执行开卖就绪自检"

// readinessAccountNotFoundMessage 是草拟目标账号不存在或不属于当前登录用户时对外返回的固定文案。
// 应用层保证该分支零模型调用，本文案不追加任何账号事实，避免把别人的配置存在性透露给调用方。
const readinessAccountNotFoundMessage = "目标账号不存在或不属于当前登录用户，本次没有调用任何模型"

// readinessUnavailableMessage 是自检或草拟依赖尚未装配时对外返回的固定文案。
// 依赖未装配属于服务端装配问题而不是输入问题，因此它落 500 而不落 400。
const readinessUnavailableMessage = "开卖就绪自检服务未启用，请联系管理员"

// readinessSnapshotFailureMessage 是快照端点在未分类失败时对外返回的固定文案。
// 仓储与上层包装的失败文本可能带出表名、列名与驱动细节，一律改写为固定文案。
const readinessSnapshotFailureMessage = "开卖就绪自检快照读取失败，请稍后重试"

// readinessCheckRunFailureMessage 是深度检测端点在未分类失败时对外返回的固定文案。
// 单项检测失败由应用层写进该项结论并以 200 返回，只有整次请求失败才会走到本文案。
const readinessCheckRunFailureMessage = "开卖就绪深度检测执行失败，请稍后重试"

// readinessDraftFailureMessage 是草拟端点在未分类失败时对外返回的固定文案。
// 既有话术读取失败的底层文本可能包含配置正文片段，绝不能原样回显给客户端。
const readinessDraftFailureMessage = "店铺话术草拟失败，请稍后重试"

// readinessDraftUpstreamMessage 是 AI 上游不可用或草拟结果未通过归一校验时对外返回的固定文案。
// 上游原始报错可能包含服务地址、模型名与请求体片段，因此只落固定文案并统一归入 502。
const readinessDraftUpstreamMessage = "AI 上游服务不可用，本次草拟未完成，请稍后重试"

// readinessPortMissingMessage 是自检能力未装配时对外返回的固定文案。
// 端口缺失属于服务端装配问题，契约里快照与深度检测都只提供 500，因此它落 500。
const readinessPortMissingMessage = "开卖就绪自检能力未接入，请联系管理员"

// readinessDraftPortMissingMessage 是草拟能力未装配时对外返回的固定文案。
// 它刻意落 502 而不是 500：草拟必然依赖上游模型，契约里草拟端点的 500 留给本地处理失败，
// 把能力不可用归入上游结果不可用可以让前端用同一套提示处理。
const readinessDraftPortMissingMessage = "店铺话术草拟能力未接入，请联系管理员"

// readinessDraftEmptyCookieIDMessage 是草拟请求缺少账号标识时对外返回的固定文案。
// 空账号标识必须在归属校验之前拦下：它既无法定位配置归属，也不能让调用方靠它读到别人的既有话术。
const readinessDraftEmptyCookieIDMessage = "请先选择草拟使用的账号"

// readinessDraftEmptyCategoryMessage 是草拟请求缺少主营品类时对外返回的固定文案。
// 全仓不存在账号级主营品类字段，品类必须由使用者输入，空白输入不允许退化成默认品类去消耗模型调用。
const readinessDraftEmptyCategoryMessage = "请先填写主营品类"

// readinessPort 返回组合根交付的开卖就绪自检与店铺话术草拟窄端口。
//
// 端口类型 ReadinessPort 由应用 Port 容器统一声明，本文件只消费不重定义：传输层重定义同名接口
// 会让同一个包出现两个互不相同的接口类型，组合根装配与 handler 调用会在收口时对不上。
// 返回值可能是 nil 接口（能力未接入或零值 Server），调用方必须先判空再使用，绝不能直接调方法。
func (server *Server) readinessPort() ReadinessPort {
	return server.applicationServiceSet().readiness
}

// readinessUserID 从认证上下文读取当前用户，并统一处理缺失会话。
// w 与 r 用于在缺失会话时写出带请求追踪标识的 401 响应；
// 返回值依次是当前登录用户主键与读取是否成功；失败时调用方必须立即返回，不得继续触碰端口。
func readinessUserID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	// identity 是认证中间件注入的最小身份视图；它只有用户主键，不含会话令牌与任何凭证。
	identity := authSess(r)
	if identity == nil {
		writeErrRequest(w, r, http.StatusUnauthorized, readinessUnauthorizedMessage)
		return 0, false
	}
	return identity.UserID, true
}

// writeReadinessSnapshotError 把快照端点的应用错误映射为统一错误信封。
//
// 映射口径：参数无效 400；权限拒绝 403；依赖未装配与其余未分类失败 500。
// 契约里快照端点只有 400、401、403、500，因此刻意不提供 404 与 502：
// 快照按用户归属读取，不存在「目标账号不存在」这种单目标语义，也不依赖任何上游服务。
//
// 全部分支取固定文案，绝不使用 err.Error()：上层包装会把仓储与驱动细节带给客户端。
func writeReadinessSnapshotError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, readinessapp.ErrInvalidRequest):
		writeErrRequest(w, r, http.StatusBadRequest, readinessInvalidRequestMessage)
	case errors.Is(err, readinessapp.ErrForbidden):
		writeErrRequest(w, r, http.StatusForbidden, readinessForbiddenMessage)
	case errors.Is(err, readinessapp.ErrUnavailable):
		writeErrRequest(w, r, http.StatusInternalServerError, readinessUnavailableMessage)
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, readinessSnapshotFailureMessage)
	}
}

// writeReadinessCheckRunError 把显式深度检测端点的应用错误映射为统一错误信封。
//
// 映射口径：参数无效与未登记动作键 400；权限拒绝 403；依赖未装配与其余未分类失败 500。
// 未登记动作键落 400 而不是 404：它是请求体内容不合法，而不是某个资源不存在。
//
// 单项检测失败不经过本函数：应用层把它写进该项结论并以 200 返回，
// 只有整次请求在执行任何检测之前就被拒绝时才会走到这里。
func writeReadinessCheckRunError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, readinessapp.ErrInvalidRequest):
		writeErrRequest(w, r, http.StatusBadRequest, readinessInvalidRequestMessage)
	case errors.Is(err, readinessapp.ErrUnknownCheckKey):
		writeErrRequest(w, r, http.StatusBadRequest, readinessUnknownActionKeyMessage)
	case errors.Is(err, readinessapp.ErrForbidden):
		writeErrRequest(w, r, http.StatusForbidden, readinessForbiddenMessage)
	case errors.Is(err, readinessapp.ErrUnavailable):
		writeErrRequest(w, r, http.StatusInternalServerError, readinessUnavailableMessage)
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, readinessCheckRunFailureMessage)
	}
}

// writeReadinessDraftError 把草拟端点的应用错误映射为统一错误信封。
//
// 映射口径：参数无效 400；权限拒绝 403；账号不存在或不归属 404；依赖未装配 500；
// AI 上游不可用或草拟结果未通过归一校验 502；其余未分类失败 500。
//
// 502 只用于模型侧失败：本地读取既有话术失败属于服务端内部问题，落 500 才能让使用者知道重试无用。
// 全部分支取固定文案，绝不回显上游原文、模型返回内容与任何既有话术正文。
func writeReadinessDraftError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, readinessapp.ErrInvalidRequest):
		writeErrRequest(w, r, http.StatusBadRequest, readinessInvalidRequestMessage)
	case errors.Is(err, readinessapp.ErrForbidden):
		writeErrRequest(w, r, http.StatusForbidden, readinessForbiddenMessage)
	case errors.Is(err, readinessapp.ErrAccountNotFound):
		writeErrRequest(w, r, http.StatusNotFound, readinessAccountNotFoundMessage)
	case errors.Is(err, readinessapp.ErrUnavailable):
		writeErrRequest(w, r, http.StatusInternalServerError, readinessUnavailableMessage)
	case errors.Is(err, readinessapp.ErrDraftUnavailable):
		writeErrRequest(w, r, http.StatusBadGateway, readinessDraftUpstreamMessage)
	default:
		writeErrRequest(w, r, http.StatusInternalServerError, readinessDraftFailureMessage)
	}
}

// getReadinessSnapshot 读取开卖就绪自检的当前快照。
//
// 本端点只读本地事实：零平台请求、零 AI token、零外部副作用。会消耗 token 或有真实外部副作用的检查项
// 在快照里恒为 not_run，必须由显式动作端点触发，因此打开面板不会消耗预算也不会真实发出通知。
// 响应禁止包含任何 Cookie、Token、密码、API Key、SMTP 凭证与渠道配置；应用层只给出固定中文结论。
func (s *Server) getReadinessSnapshot(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户；自检按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := readinessUserID(w, r)
	if !ok {
		return
	}
	// port 是组合根交付的自检窄端口；能力未接入时落 500 而不是 panic。
	port := s.readinessPort()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, readinessPortMissingMessage)
		return
	}
	// snapshot、snapshotErr 保存应用层快照与读取失败原因；本端点不存在重试，失败即返回。
	snapshot, snapshotErr := port.Snapshot(r.Context(), userID)
	if snapshotErr != nil {
		writeReadinessSnapshotError(w, r, snapshotErr)
		return
	}
	writeJSON(w, http.StatusOK, newReadinessSnapshotResponse(snapshot))
}

// postReadinessChecks 显式执行使用者勾选的深度自检项。
//
// 只有本端点才会真正消耗 AI token 或产生外部副作用（真发通知），因此必须由使用者显式点击触发。
// 空动作键或未登记动作键一律 400 且不执行任何检测；单项失败只写进该项结论并以 200 返回，
// 不把已跑出的结果整体翻成错误状态——丢掉已得结果会让使用者无从判断哪些项已经跑过。
func (s *Server) postReadinessChecks(w http.ResponseWriter, r *http.Request) {
	// req 是显式深度检测请求体 DTO；它只承载动作键，不承载任何检查项标识或凭证。
	var req readinessCheckRunRequest
	// decodeErr 保存请求体解析的失败原因；格式错误一律 400 且不执行任何检测。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, readinessMalformedBodyMessage)
		return
	}
	// userID、ok 保存认证会话中的当前用户；深度检测按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := readinessUserID(w, r)
	if !ok {
		return
	}
	// port 是组合根交付的自检窄端口；能力未接入时落 500 而不是 panic。
	port := s.readinessPort()
	if port == nil {
		writeErrRequest(w, r, http.StatusInternalServerError, readinessPortMissingMessage)
		return
	}
	// result、runErr 保存本次实际执行的结论与整次请求的失败原因；动作键去重与合法性判定全部在应用层完成。
	result, runErr := port.RunChecks(r.Context(), userID, req.Keys)
	if runErr != nil {
		writeReadinessCheckRunError(w, r, runErr)
		return
	}
	writeJSON(w, http.StatusOK, newReadinessCheckRunResponse(result))
}

// postReadinessDrafts 按主营品类用 AI 草拟四类店铺话术建议。
//
// 处理顺序不可调整：先解析请求体，再取会话用户，再校验两个入参非空，最后才取出端口调用应用层。
// 账号归属校验由应用层在读取任何既有话术与调用任何模型之前完成，本层刻意不再叠一道传输层归属校验：
// 传输层若把「账号属于他人」单独翻成 403，就等于向调用方泄露他人账号的存在性，
// 应用层把不归属与不存在统一收敛为 404 正是为了消除这个预言机。
//
// 本端点只返回建议，绝不写入任何配置：写入必须由使用者逐条勾选后调用既有写入端点完成。
// 响应禁止包含任何 Cookie、Token、密码、API Key、SMTP 凭证与渠道配置；
// AI 上游的原始报错文本一律改写为固定中文文案。
func (s *Server) postReadinessDrafts(w http.ResponseWriter, r *http.Request) {
	// req 是草拟请求体 DTO；账号标识与主营品类都由使用者给出，本层不填任何占位值。
	var req readinessDraftRequest
	// decodeErr 保存请求体解析的失败原因；格式错误一律 400 且零模型调用。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, readinessMalformedBodyMessage)
		return
	}
	// userID、ok 保存认证会话中的当前用户；草拟按用户归属，缺失会话时请求不具备业务身份。
	userID, ok := readinessUserID(w, r)
	if !ok {
		return
	}
	// cookieID 是去除首尾空白后的账号标识；应用层按归一后的值定位配置归属，避免两处口径分叉。
	cookieID := strings.TrimSpace(req.CookieID)
	// category 是去除首尾空白后的主营品类文本；空白品类必须在应用层调用之前拦下，
	// 否则它会被应用层按参数无效翻成与账号不存在混在一起的通用错误。
	category := strings.TrimSpace(req.Category)
	if cookieID == "" {
		writeErrRequest(w, r, http.StatusBadRequest, readinessDraftEmptyCookieIDMessage)
		return
	}
	if category == "" {
		writeErrRequest(w, r, http.StatusBadRequest, readinessDraftEmptyCategoryMessage)
		return
	}
	// port 是组合根交付的草拟窄端口；草拟必然依赖上游模型，因此能力未接入落 502 而不是 500。
	// 端口为 nil 时本层不会读取任何账号事实，因此不存在「端口缺失导致读到别人配置」的路径。
	port := s.readinessPort()
	if port == nil {
		writeErrRequest(w, r, http.StatusBadGateway, readinessDraftPortMissingMessage)
		return
	}
	// draft、draftErr 保存合并既有配置事实后的草拟结果与失败原因；本端点一次调用最多对应一次模型请求，绝不重试。
	draft, draftErr := port.DraftShopContent(r.Context(), userID, cookieID, category)
	if draftErr != nil {
		writeReadinessDraftError(w, r, draftErr)
		return
	}
	writeJSON(w, http.StatusOK, newReadinessDraftResponse(draft))
}
