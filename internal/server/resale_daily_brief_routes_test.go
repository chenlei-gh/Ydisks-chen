package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// TestResaleDailyBriefRoutesRegisteredReadOnlyAndLocal 验证第十五批 7 个定稿路由全部挂载，且不存在自动改价或平台写回类简报旁路路由。
func TestResaleDailyBriefRoutesRegisteredReadOnlyAndLocal(t *testing.T) {
	// srv、_、cleanup 分别是完整测试 HTTP 服务、数据库句柄与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// registered 收集 chi 路由树中所有小写方法名与路径的组合键。
	registered := make(map[string]struct{})
	// walkErr 保存遍历 chi 路由树的错误。
	walkErr := chi.Walk(srv.Router(), func(method string, route string, handler http.Handler, middlewares ...func(http.Handler) http.Handler) error {
		// handler 与 middlewares 由 chi 遍历回调传入；本测试只核对路由方法与路径。
		_ = handler
		_ = middlewares
		// key 是当前路由的小写方法加路径唯一标识。
		key := strings.ToLower(method) + " " + route
		registered[key] = struct{}{}
		if strings.Contains(route, "daily-brief") || strings.Contains(route, "advanced-models") {
			// 简报与进阶模型路径下严禁出现改价、下架、确认发货等平台写动作后缀。
			if strings.Contains(route, "reprice") || strings.Contains(route, "downshelf") || strings.Contains(route, "ship") {
				t.Errorf("每日简报与进阶模型不得挂载平台写动作路由: %s", key)
			}
			if method != http.MethodGet && method != http.MethodPut && method != http.MethodPost {
				t.Errorf("每日简报与进阶模型只允许 GET/PUT/POST 方法，实际: %s", key)
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("遍历路由树失败: %v", walkErr)
	}
	// expectedRoutes 是设计定稿 E.1 冻结的 7 个方法加路径组合。
	expectedRoutes := []string{
		"get /api/v1/resale/daily-brief/settings",
		"put /api/v1/resale/daily-brief/settings",
		"get /api/v1/resale/daily-brief/runs",
		"post /api/v1/resale/daily-brief/preview",
		"post /api/v1/resale/daily-brief/send",
		"get /api/v1/resale/advanced-models/snapshot",
		"get /api/v1/resale/advanced-models/bocpd",
	}
	for _, routeKey := range expectedRoutes { // routeKey 是待核对的单个方法加路径组合。
		if _, ok := registered[routeKey]; !ok { // ok 表示该路由是否已在 chi 树中命中。
			t.Errorf("缺少定稿路由: %s", routeKey)
		}
	}
}
