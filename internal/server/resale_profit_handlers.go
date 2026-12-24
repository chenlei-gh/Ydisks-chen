package server

import (
	"net/http"
)

// summarizeResaleProfits 按类目、批次与成交月份聚合当前用户的毛利结论。
// 明细可能被硬上限截断，响应用 truncated 与 warnings 显式标记，看板不得把截断结果当作完整数据。
// 本端点只读本地数据，不发起任何平台请求。
func (s *Server) summarizeResaleProfits(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// summary、err 保存毛利结论与聚合失败原因。
	summary, err := s.resaleApplication().SummarizeProfits(r.Context(), userID)
	if err != nil {
		writeResaleError(w, r, err, "查询毛利汇总失败")
		return
	}
	writeJSON(w, http.StatusOK, newResaleProfitSummaryResponse(summary))
}

// listResalePressures 返回已上架未售且超过压货阈值的采购单与降价建议。
// 压货阈值按用户隔离：使用者没有成本参数时阈值为 0，提醒关闭并返回空列表。
// 建议只提示：本端点不调用任何改价接口，也不代替使用者决定是否下架。
func (s *Server) listResalePressures(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// pressures、err 保存压货提醒列表与查询失败原因。
	pressures, err := s.resaleApplication().ListPressures(r.Context(), userID)
	if err != nil {
		writeResaleError(w, r, err, "查询压货提醒失败")
		return
	}
	writeJSON(w, http.StatusOK, newResalePressureResponses(pressures))
}
