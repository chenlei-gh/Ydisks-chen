package server

import (
	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/auth"
)

// mountVersionedReadinessRoutes 挂载开卖就绪自检的 `/api/v1/readiness` 入口。
//
// 三个端点一律挂管理员组：自检快照会暴露账号与配置事实（账号启用状态、续期计划健康度、AI 与通知是否已配置、
// 自动化门禁开关现状），草拟端点会真实消耗 AI token，通知渠道深度检测会真实发出通知。
// 因此它们不新增任何非管理员入口，只在管理员权限边界内可达。
func (s *Server) mountVersionedReadinessRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		// r 是本组的局部路由器；三个中间件依次完成会话解析、强制登录与强制管理员校验。
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)
		r.Use(auth.RequireAdmin)
		// 快照只读本地事实，不重跑任何检查，因此它是本组唯一的 GET 端点。
		r.Get("/api/v1/readiness/snapshot", s.getReadinessSnapshot)
		// 深度检测会真实消耗 token 或真实发出通知，只提供显式 POST 入口，不提供任何自动巡检路径。
		r.Post("/api/v1/readiness/checks", s.postReadinessChecks)
		// 草拟只返回建议不写入配置；写入必须由使用者逐条勾选后调用既有写入端点完成。
		r.Post("/api/v1/readiness/drafts", s.postReadinessDrafts)
	})
}
