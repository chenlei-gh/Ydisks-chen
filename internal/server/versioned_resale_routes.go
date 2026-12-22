package server

import (
	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/auth"
)

// mountVersionedResaleRoutes 挂载转卖采购台账与成本参数的 `/api/v1/resale` 入口。
// 本入口只读写本地台账，不发起任何平台请求。
func (s *Server) mountVersionedResaleRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)

		r.Get("/api/v1/resale/purchases", s.listResalePurchases)
		r.Post("/api/v1/resale/purchases", s.createResalePurchase)
		r.Get("/api/v1/resale/purchases/{purchase_id}", s.getResalePurchase)
		r.Put("/api/v1/resale/purchases/{purchase_id}", s.updateResalePurchase)
		r.Delete("/api/v1/resale/purchases/{purchase_id}", s.deleteResalePurchase)

		r.Get("/api/v1/resale/cost-settings", s.getResaleCostSettings)
		r.Put("/api/v1/resale/cost-settings", s.saveResaleCostSettings)
	})
}
