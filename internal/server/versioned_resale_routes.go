package server

import (
	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/auth"
)

// mountVersionedResaleRoutes 挂载转卖工作台的 `/api/v1/resale` 入口。
// 除行情搜索外的入口都只读写本地数据；行情搜索每次请求最多对应一次平台请求，且账号归属在 handler 内先于应用层校验。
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

		r.Post("/api/v1/resale/market/searches", s.searchResaleMarket)
		r.Get("/api/v1/resale/market/samples", s.listResaleMarketSamples)
		r.Get("/api/v1/resale/market/categories", s.listResaleMarketCategories)
		r.Get("/api/v1/resale/market/stats", s.getResaleMarketKeywordStats)
		r.Get("/api/v1/resale/market/category-stats", s.getResaleMarketCategoryStats)

		r.Post("/api/v1/resale/candidates", s.createResaleCandidate)
		r.Get("/api/v1/resale/candidates", s.listResaleCandidates)
		r.Get("/api/v1/resale/candidates/{candidate_id}", s.getResaleCandidate)
		r.Put("/api/v1/resale/candidates/{candidate_id}/decision", s.updateResaleCandidateDecision)
		r.Delete("/api/v1/resale/candidates/{candidate_id}", s.deleteResaleCandidate)
		r.Post("/api/v1/resale/candidates/{candidate_id}/screen", s.screenResaleCandidate)
	})
}
