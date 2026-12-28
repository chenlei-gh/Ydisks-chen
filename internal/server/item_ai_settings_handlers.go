package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	itemapp "xianyu-go/internal/application/items"
	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/auth"
)

// ItemKnowledgeResyncPort 定义商品 AI 知识库一键重同步能力；实现方必须按用户归属授权并复用上架门禁口径。
type ItemKnowledgeResyncPort interface {
	// ResyncItemFacts 重新同步指定上架商品的公开事实到知识库系统区，返回写入的系统区正文与同步时间（Unix 秒）。
	ResyncItemFacts(context.Context, int64, string, string) (string, int64, error)
}

// itemKnowledgeResyncApplication 返回商品 AI 知识库一键重同步用例。
func (server *Server) itemKnowledgeResyncApplication() ItemKnowledgeResyncPort {
	return server.applicationServiceSet().itemKnowledgeResync
}

// itemAISettingsUpdateRequest 是保存商品级 AI 配置的 HTTP 请求 DTO。
// 它只覆盖人工区：系统区与接管标记由上架同步独占写入，因此本 DTO 刻意不包含这三个字段，
// 让前端无法通过 PUT 写入系统区，从而在传输层守住「人工永不覆盖系统区、系统永不写人工区」的双向隔离。
type itemAISettingsUpdateRequest struct {
	// AIOverride 是 inherit、enabled 或 disabled 三态值。
	AIOverride string `json:"ai_override"`
	// ItemContext 是商品专属客服资料（人工区），上限由应用层按 Unicode 字符数校验。
	ItemContext string `json:"item_context"`
}

// itemAISettingsResponse 是商品级 AI 配置接口的具名响应 DTO。
// 系统区三字段恒定出现（无独立记录时为空串、假与 0），因此它们在 OpenAPI 中是 required，前端无需做缺失兜底。
type itemAISettingsResponse struct {
	// CookieID 是商品所属账号标识。
	CookieID string `json:"cookie_id"`
	// ItemID 是平台商品标识。
	ItemID string `json:"item_id"`
	// AIOverride 是 inherit、enabled 或 disabled。
	AIOverride string `json:"ai_override"`
	// ItemContext 是商品专属客服资料（人工区），可由本接口的 PUT 写入。
	ItemContext string `json:"item_context"`
	// SyncedContext 是系统区：上架成功后由同步流程写入的公开商品事实；只读，本接口任何写入路径都不得改它。
	// 它会被注入 AI 提示词，因此只允许包含可对买家披露的事实，绝不包含成本、底价或毛利数值。
	SyncedContext string `json:"synced_context"`
	// ContextManualLocked 表示人工区是否已被人工接管；该值只升不降，仅表达「人工区归人工」。
	ContextManualLocked bool `json:"context_manual_locked"`
	// SyncedAtUnix 是系统区最近一次同步时间（Unix 秒）；0 表示从未同步，不等于 1970 年。
	SyncedAtUnix int64 `json:"synced_at_unix"`
}

// getItemAISettings 返回单件商品的完整 AI 配置；无独立记录时返回继承账号配置。
func (s *Server) getItemAISettings(w http.ResponseWriter, r *http.Request) {
	// cookieID 和 itemID 是当前请求定位商品的稳定标识。
	cookieID, itemID := chi.URLParam(r, "cookie_id"), chi.URLParam(r, "item_id")
	if !s.requireCookieOwnership(w, r, cookieID) {
		return
	}
	// session 保存认证中间件注入的当前用户身份。
	session := auth.SessionFromContext(r.Context())
	// settings 和 err 是应用服务完成归属校验后的商品配置结果。
	settings, err := s.itemAISettingsApplication().Get(r.Context(), session.UserID, cookieID, itemID)
	if err != nil {
		s.writeItemAISettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, itemAISettingsHTTPResponse(settings))
}

// updateItemAISettings 校验并保存单件商品的 AI 覆盖状态和专属资料。
func (s *Server) updateItemAISettings(w http.ResponseWriter, r *http.Request) {
	// cookieID 和 itemID 是当前请求定位商品的稳定标识。
	cookieID, itemID := chi.URLParam(r, "cookie_id"), chi.URLParam(r, "item_id")
	if !s.requireCookieOwnership(w, r, cookieID) {
		return
	}
	// request 保存解码后的商品 AI 配置。
	var request itemAISettingsUpdateRequest
	if // err 是请求正文解码错误。
	err := decodeJSON(r, &request); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// session 保存认证中间件注入的当前用户身份。
	session := auth.SessionFromContext(r.Context())
	// settings 是传入应用服务的商品级 AI 配置模型。
	settings := itemapp.ItemAISettings{CookieID: cookieID, ItemID: itemID, Override: request.AIOverride, Context: request.ItemContext}
	if // err 是商品 AI 配置保存失败原因。
	err := s.itemAISettingsApplication().Save(r.Context(), session.UserID, settings); err != nil {
		s.writeItemAISettingsError(w, err)
		return
	}
	// saved 是删除默认记录或规范化保存后的最终配置。
	// saved 和 err 是保存后重新读取的规范化配置及读取错误。
	saved, err := s.itemAISettingsApplication().Get(r.Context(), session.UserID, cookieID, itemID)
	if err != nil {
		s.writeItemAISettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, itemAISettingsHTTPResponse(saved))
}

// writeItemAISettingsError 将应用层稳定错误映射为 HTTP 状态。
func (s *Server) writeItemAISettingsError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, itemapp.ErrItemAISettingsForbidden):
		writeErr(w, http.StatusForbidden, err.Error())
	case errors.Is(err, itemapp.ErrItemAISettingsItemNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, itemapp.ErrItemAISettingsInvalidOverride), errors.Is(err, itemapp.ErrItemAISettingsContextTooLong), errors.Is(err, itemapp.ErrItemAISettingsInvalidContext):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, "商品 AI 配置操作失败")
	}
}

// resyncItemAISettings 把指定上架商品的公开事实重新写入知识库系统区，并返回同步后的完整商品 AI 配置。
// 它只写系统区：人工区与三态覆盖不参与本端点，成功后必须重新读取完整配置返回，
// 而不是只回本次写入的事实文本——否则前端无法在同一响应里同时刷新人工区与系统区。
func (s *Server) resyncItemAISettings(w http.ResponseWriter, r *http.Request) {
	// cookieID 和 itemID 是当前请求定位商品的稳定标识。
	cookieID, itemID := chi.URLParam(r, "cookie_id"), chi.URLParam(r, "item_id")
	if !s.requireCookieOwnership(w, r, cookieID) {
		return
	}
	// session 保存认证中间件注入的当前用户身份。
	session := auth.SessionFromContext(r.Context())
	// resyncPort 是本端点唯一允许使用的重同步能力；组合根未接入商品用例时为 nil，此时按能力不可用处理。
	resyncPort := s.itemKnowledgeResyncApplication()
	if resyncPort == nil {
		writeErr(w, http.StatusInternalServerError, "商品知识库重同步失败")
		return
	}
	// _, _, resyncErr 是本次写入的系统区正文、同步时间（Unix 秒）和失败原因；
	// 成功路径不回传这两个值：本端点只向客户端返回重新读取后的完整配置，避免响应出现第二个 DTO 形态。
	if _, _, resyncErr := resyncPort.ResyncItemFacts(r.Context(), session.UserID, cookieID, itemID); resyncErr != nil {
		writeItemKnowledgeResyncError(w, resyncErr)
		return
	}
	// saved、savedErr 是重同步落库后重新读取的规范化完整配置及读取失败原因。
	saved, savedErr := s.itemAISettingsApplication().Get(r.Context(), session.UserID, cookieID, itemID)
	if savedErr != nil {
		writeItemKnowledgeResyncError(w, savedErr)
		return
	}
	writeJSON(w, http.StatusOK, itemAISettingsHTTPResponse(saved))
}

// writeItemKnowledgeResyncError 把重同步链路的稳定应用错误映射为统一错误包络与 HTTP 状态。
// 每个分支都取哨兵错误的固定文案而不是 err.Error()：上层一旦用 fmt.Errorf 包装上下文，
// 透传 err.Error() 会把仓储或 SQL 细节带给客户端；匹配仍用 errors.Is 以兼容包装错误。
func writeItemKnowledgeResyncError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, resaleapp.ErrKnowledgeResyncNoListedPurchase):
		writeErr(w, http.StatusNotFound, resaleapp.ErrKnowledgeResyncNoListedPurchase.Error())
	case errors.Is(err, resaleapp.ErrInspectionNotFound):
		writeErr(w, http.StatusConflict, resaleapp.ErrInspectionNotFound.Error())
	case errors.Is(err, resaleapp.ErrInspectionNotPassed):
		writeErr(w, http.StatusConflict, resaleapp.ErrInspectionNotPassed.Error())
	case errors.Is(err, resaleapp.ErrDraftNotFound):
		writeErr(w, http.StatusNotFound, resaleapp.ErrDraftNotFound.Error())
	case errors.Is(err, itemapp.ErrItemAISettingsForbidden):
		writeErr(w, http.StatusForbidden, itemapp.ErrItemAISettingsForbidden.Error())
	case errors.Is(err, itemapp.ErrItemAISettingsItemNotFound):
		writeErr(w, http.StatusNotFound, itemapp.ErrItemAISettingsItemNotFound.Error())
	default:
		writeErr(w, http.StatusInternalServerError, "商品知识库重同步失败")
	}
}

// itemAISettingsHTTPResponse 将应用模型转换为具名成功响应 DTO。
// 系统区三字段原样透传：响应只读展示，不在此处做任何裁剪或改写，避免传输层成为两区隔离的第三个写入方。
func itemAISettingsHTTPResponse(settings itemapp.ItemAISettings) itemAISettingsResponse {
	return itemAISettingsResponse{
		CookieID:            settings.CookieID,
		ItemID:              settings.ItemID,
		AIOverride:          settings.Override,
		ItemContext:         settings.Context,
		SyncedContext:       settings.SyncedContext,
		ContextManualLocked: settings.ContextManualLocked,
		SyncedAtUnix:        settings.SyncedAtUnix,
	}
}
