package server

import (
	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/auth"
)

const (
	// recoveryOverviewPath 是恢复进度概览与账本汇总查询接口路径。
	recoveryOverviewPath = "/api/v1/recovery/overview"
	// recoveryLedgerPath 是恢复回复账本明细查询接口路径。
	recoveryLedgerPath = "/api/v1/recovery/ledger"
	// recoveryLedgerResolvePath 是人工核对单条账本记录的接口路径。
	recoveryLedgerResolvePath = "/api/v1/recovery/ledger/{entry_id}/resolve"
	// recoveryAccountTriggerPath 是手动触发单账号恢复扫描的接口路径。
	recoveryAccountTriggerPath = "/api/v1/recovery/accounts/{account_id}/trigger"
)

// mountVersionedRecoveryRoutes 挂载需要登录认证的恢复进度查询、人工核对与手动触发路由。
func (s *Server) mountVersionedRecoveryRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)
		r.Get(recoveryOverviewPath, s.getRecoveryOverview)
		r.Get(recoveryLedgerPath, s.listRecoveryLedger)
		r.Post(recoveryLedgerResolvePath, s.resolveRecoveryLedgerEntry)
		r.Post(recoveryAccountTriggerPath, s.triggerAccountRecovery)
	})
}
