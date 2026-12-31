package server

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
	"github.com/go-chi/chi/v5"
)

// openAPIContractOnce 保证同一份 OpenAPI 契约文档及其路由器在整个测试进程内只解析、校验和构建一次。
var openAPIContractOnce sync.Once

// openAPIContractDoc 是全部契约测试共享的只读 OpenAPI 文档；解析完成后任何测试都不得修改其内容。
var openAPIContractDoc *openapi3.T

// openAPIContractRouter 是由共享文档构建的只读路由器；构建完成后 FindRoute 只读取路径树，可供多个测试安全并发调用。
var openAPIContractRouter routers.Router

// openAPIContractLoadErr 保存共享文档首次解析失败的原因，供各测试在 once.Do 外转为自身失败。
var openAPIContractLoadErr error

// openAPIContractRouterErr 保存共享路由器首次构建（含契约语义校验）失败的原因，供各测试在 once.Do 外转为自身失败。
var openAPIContractRouterErr error

// loadSharedOpenAPIDoc 返回进程内共享的只读 OpenAPI 契约文档，避免每个契约场景重复解析同一份 YAML。
func loadSharedOpenAPIDoc(t *testing.T) *openapi3.T {
	t.Helper()
	loadSharedOpenAPIContract()
	if openAPIContractLoadErr != nil {
		t.Fatalf("加载 OpenAPI 契约失败: %v", openAPIContractLoadErr)
	}
	return openAPIContractDoc
}

// loadSharedOpenAPIRouter 返回进程内共享的只读 OpenAPI 路由器，避免每个响应契约场景重复执行契约校验与路由树构建。
func loadSharedOpenAPIRouter(t *testing.T) routers.Router {
	t.Helper()
	loadSharedOpenAPIContract()
	if openAPIContractLoadErr != nil {
		t.Fatalf("加载 OpenAPI 契约失败: %v", openAPIContractLoadErr)
	}
	if openAPIContractRouterErr != nil {
		t.Fatalf("构建 OpenAPI 路由器失败: %v", openAPIContractRouterErr)
	}
	return openAPIContractRouter
}

// loadSharedOpenAPIContract 在 sync.Once 保护下解析并构建共享契约对象；闭包内不调用 testing 方法，只记录错误供调用方判断。
func loadSharedOpenAPIContract() {
	openAPIContractOnce.Do(func() {
		// specPath 是从 Server 包测试工作目录定位到唯一 OpenAPI 契约源的相对路径。
		specPath := filepath.Join("..", "..", "api", "openapi.yaml")
		// document、loadErr 分别是解析后的契约文档和加载失败原因，仅在本闭包内赋值给包级共享变量。
		document, loadErr := openapi3.NewLoader().LoadFromFile(specPath)
		if loadErr != nil {
			openAPIContractLoadErr = loadErr
			return
		}
		// router、routerErr 分别是由共享文档构建的路由器和构建失败原因；legacy.NewRouter 内部会先完成契约语义校验。
		router, routerErr := legacy.NewRouter(document)
		if routerErr != nil {
			openAPIContractRouterErr = routerErr
		}
		openAPIContractDoc = document
		openAPIContractRouter = router
	})
}

// TestOpenAPIRoutesMatchRouter 验证 OpenAPI 与实际 chi 路由树双向覆盖，包含动态 prefix 挂载的订单刷新路由。
func TestOpenAPIRoutesMatchRouter(t *testing.T) {
	// document 是进程内共享的只读已解析规范，本测试仍独立执行语义校验。
	document := loadSharedOpenAPIDoc(t)
	// validationErr 表示规范不满足 OpenAPI 语义规则的原因。
	if validationErr := document.Validate(context.Background()); validationErr != nil {
		t.Fatalf("OpenAPI 契约无效: %v", validationErr)
	}
	// server、_、cleanup 分别是完整 chi Router、测试数据库句柄和资源释放函数。
	server, _, cleanup := newTestServer(t)
	defer cleanup()
	// actualRoutes 保存 Router 实际暴露的版本化 HTTP operation。
	actualRoutes := make(map[string]struct{})
	// walkErr 表示 chi 遍历路由树失败的原因。
	walkErr := chi.Walk(server.Router(), func(method string, route string, handler http.Handler, middlewares ...func(http.Handler) http.Handler) error {
		// handler、middlewares 是 chi 提供的实际终点与中间件链；本测试仅校验方法和路径。
		_ = handler
		_ = middlewares
		// canonical 表示当前路由是否必须由 OpenAPI 登记。
		canonical := route == "/health" || strings.HasPrefix(route, "/api/v1/")
		if canonical {
			actualRoutes[strings.ToLower(method)+" "+route] = struct{}{}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("遍历 chi 路由树失败: %v", walkErr)
	}
	// specRoutes 保存文档登记的版本化 HTTP operation。
	specRoutes := make(map[string]struct{})
	for _, path := range document.Paths.Keys() { // path 是当前 OpenAPI 路径模板。
		for method := range document.Paths.Find(path).Operations() { // method 是当前路径声明的 HTTP 方法。
			specRoutes[strings.ToLower(method)+" "+path] = struct{}{}
		}
	}
	for route := range actualRoutes { // route 是实际 Router 中需要契约覆盖的 operation。
		if _, exists := specRoutes[route]; !exists {
			t.Errorf("实际路由未登记到 OpenAPI: %s", route)
		}
	}
	for route := range specRoutes { // route 是 OpenAPI 中必须有真实 Router 对应项的 operation。
		if _, exists := actualRoutes[route]; !exists {
			t.Errorf("OpenAPI 路由不存在于实际 Router: %s", route)
		}
	}
}
