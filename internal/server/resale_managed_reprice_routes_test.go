package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// TestResaleManagedRepriceRoutesRegisteredWithoutWriteback 验证 8 个定稿路由全部挂载，且代码层面不存在任何换题写回入口。
func TestResaleManagedRepriceRoutesRegisteredWithoutWriteback(t *testing.T) {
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
		if strings.Contains(route, "writeback") || strings.Contains(route, "copy-advice/apply") {
			t.Errorf("严禁注册换题写回路由: %s", key)
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("遍历路由树失败: %v", walkErr)
	}
	// expectedRoutes 是设计定稿 E.1 冻结的 8 个方法加路径组合。
	expectedRoutes := []string{
		"get /api/v1/resale/managed-reprice/settings",
		"put /api/v1/resale/managed-reprice/settings",
		"get /api/v1/resale/managed-reprice/policies",
		"put /api/v1/resale/managed-reprice/policies",
		"post /api/v1/resale/managed-reprice/circuits/{cookie_id}/reset",
		"post /api/v1/resale/managed-reprice/run",
		"post /api/v1/resale/purchases/{purchase_id}/stale-advice",
		"post /api/v1/resale/purchases/{purchase_id}/copy-advice",
	}
	for _, routeKey := range expectedRoutes { // routeKey 是待核对的单个方法加路径组合。
		if _, ok := registered[routeKey]; !ok { // ok 表示该路由是否已在 chi 树中命中。
			t.Errorf("缺少定稿路由: %s", routeKey)
		}
	}
}
