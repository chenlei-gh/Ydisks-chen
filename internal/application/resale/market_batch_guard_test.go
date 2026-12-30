package resale

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// assertSourceHasNoForbiddenDependencies 解析一个生产源码文件，检查导入路径及指定服务字段类型不含平台依赖标记。
// structName 为空时只检查导入；directory、fileName 定位同目录源码，forbidden 是禁止出现的依赖子串闭集。
func assertSourceHasNoForbiddenDependencies(t *testing.T, directory, fileName, structName string, forbidden []string) {
	t.Helper()
	// parsedFile、parseErr 保存抽象语法树与解析失败原因；不需要注释节点，因此不启用解析注释。
	parsedFile, parseErr := parser.ParseFile(token.NewFileSet(), filepath.Join(directory, fileName), nil, 0)
	if parseErr != nil {
		t.Fatalf("解析 %s 失败: %v", fileName, parseErr)
	}
	// imported 是当前遍历的导入声明。
	for _, imported := range parsedFile.Imports {
		// importPath、unquoteErr 保存去除引号后的导入路径与解析失败原因。
		importPath, unquoteErr := strconv.Unquote(imported.Path.Value)
		if unquoteErr != nil {
			t.Fatalf("解析 %s 的导入路径失败: %v", fileName, unquoteErr)
		}
		// marker 是当前禁止出现在平台无关应用服务中的依赖标记。
		for _, marker := range forbidden {
			if strings.Contains(importPath, marker) {
				t.Errorf("%s 不得导入平台依赖 %q: %s", fileName, marker, importPath)
			}
		}
	}
	if structName == "" {
		return
	}
	// structFound 标记是否找到待检查的服务结构体，避免类型改名后守护测试假通过。
	structFound := false
	// declaration 是当前遍历的顶层声明。
	for _, declaration := range parsedFile.Decls {
		// generalDeclaration、isGeneral 保存通用声明及类型转换结果；只处理 import、const、var、type 所属节点。
		generalDeclaration, isGeneral := declaration.(*ast.GenDecl)
		if !isGeneral {
			continue
		}
		// specification 是当前通用声明中的单个规格。
		for _, specification := range generalDeclaration.Specs {
			// typeSpecification、isType 保存类型声明及转换结果。
			typeSpecification, isType := specification.(*ast.TypeSpec)
			if !isType || typeSpecification.Name.Name != structName {
				continue
			}
			// structType、isStruct 保存目标结构体字段表及转换结果。
			structType, isStruct := typeSpecification.Type.(*ast.StructType)
			if !isStruct {
				t.Fatalf("%s 必须是结构体才能执行字段依赖检查", structName)
			}
			structFound = true
			// field 是当前遍历的服务依赖字段。
			for _, field := range structType.Fields.List {
				// fieldType 是字段类型的源码文本，只比较类型本身而不误扫业务注释。
				fieldType := types.ExprString(field.Type)
				// marker 是当前禁止出现的平台依赖标记。
				for _, marker := range forbidden {
					if strings.Contains(fieldType, marker) {
						t.Errorf("%s.%s 字段类型不得包含平台依赖 %q: %s", structName, field.Names, marker, fieldType)
					}
				}
			}
		}
	}
	if !structFound {
		t.Fatalf("未找到 %s，无法证明应用服务没有平台依赖注入点", structName)
	}
}

// TestMarketBatchServicesHaveNoPlatformDependencies 用源码结构证明筛选与对账服务没有平台客户端注入点。
func TestMarketBatchServicesHaveNoPlatformDependencies(t *testing.T) {
	// sourceFile、sourceOK 保存当前测试源码路径与运行时定位结果；忽略程序计数器与行号。
	_, sourceFile, _, sourceOK := runtime.Caller(0)
	if !sourceOK {
		t.Fatal("无法定位批量守护测试源码目录")
	}
	// sourceDirectory 是全部待检查生产源码所在的应用包目录。
	sourceDirectory := filepath.Dir(sourceFile)
	// screeningForbidden 是筛选链路禁止依赖的平台实现标记。
	screeningForbidden := []string{"mtop", "browser", "net/http"}
	assertSourceHasNoForbiddenDependencies(t, sourceDirectory, "screening.go", "", screeningForbidden)
	// ScreeningService 的实际结构体定义位于 market.go，检查真实定义而不是假设它位于 screening.go。
	assertSourceHasNoForbiddenDependencies(t, sourceDirectory, "market.go", "ScreeningService", screeningForbidden)
	// reconcileForbidden 额外禁止整套平台协议包，确保对账只消费本地窄端口。
	reconcileForbidden := []string{"mtop", "browser", "net/http", "internal/xianyu"}
	assertSourceHasNoForbiddenDependencies(t, sourceDirectory, "reconcile.go", "ReconcileService", reconcileForbidden)
}

// TestMarketBatchReconcileTruncatesBeforeTouchingStores 验证 250 个订单只按升序处理前 200 个，后 50 个完全未读取。
func TestMarketBatchReconcileTruncatesBeforeTouchingStores(t *testing.T) {
	// f 是开关开启且每笔订单均可成功登记的默认对账夹具。
	f := newReconcileTestFixture(t)
	// changes 以订单标识降序输入 250 条净状态变化，验证服务先排序再截断。
	changes := make([]OrderStatusObservation, 0, 250)
	// index 是当前构造的输入位置，订单标识取 249-index 以形成逆序输入。
	for index := 0; index < 250; index++ {
		changes = append(changes, OrderStatusObservation{OrderID: fmt.Sprintf("order-%03d", 249-index), FromStatus: "processing", ToStatus: "pending_ship"})
	}
	f.service.ObserveCommittedOrders(context.Background(), 1, changes)
	if f.orders.getByOrderCalls != MaxReconcileOrdersPerBatch || f.orders.getCandidateCalls != MaxReconcileOrdersPerBatch || f.listed.calls != MaxReconcileOrdersPerBatch || f.sales.calls != MaxReconcileOrdersPerBatch {
		t.Fatalf("每个订单端口都必须严格停在 200 次: salesRead=%d candidates=%d listed=%d register=%d", f.orders.getByOrderCalls, f.orders.getCandidateCalls, f.listed.calls, f.sales.calls)
	}
	if len(f.orders.candidateOrderIDs) != MaxReconcileOrdersPerBatch || f.orders.candidateOrderIDs[0] != "order-000" || f.orders.candidateOrderIDs[MaxReconcileOrdersPerBatch-1] != "order-199" {
		t.Fatalf("处理顺序必须升序且仅保留前 200 单: %+v", f.orders.candidateOrderIDs)
	}
	// touchedOrders 保存实际读取过候选事实的订单，用于逐项证明超出部分完全未触碰。
	touchedOrders := make(map[string]bool, len(f.orders.candidateOrderIDs))
	// orderID 是当前实际处理过的订单标识。
	for _, orderID := range f.orders.candidateOrderIDs {
		touchedOrders[orderID] = true
	}
	// skippedIndex 遍历按升序应被截断的 200 至 249 号订单。
	for skippedIndex := MaxReconcileOrdersPerBatch; skippedIndex < 250; skippedIndex++ {
		// skippedOrderID 是当前不得被任何候选读取触碰的订单标识。
		skippedOrderID := fmt.Sprintf("order-%03d", skippedIndex)
		if touchedOrders[skippedOrderID] {
			t.Fatalf("超出单批硬上限的订单被意外处理: %s", skippedOrderID)
		}
	}
	if f.settings.getCalls != 1 || len(f.cases.records) != 0 || len(f.notifier.notifications) != 0 {
		t.Fatalf("大批成功登记只准读取一次开关且不得创建人工待办: settings=%d records=%d notifications=%d", f.settings.getCalls, len(f.cases.records), len(f.notifier.notifications))
	}
}

// TestMarketBatchScreeningRejectsOversizedBatchBeforeStores 验证超上限筛选在本地仓储与流动性读取前直接失败。
func TestMarketBatchScreeningRejectsOversizedBatchBeforeStores(t *testing.T) {
	// f 是全部依赖均为内存替身的筛选服务。
	f := newScreeningFixture(t, nil)
	// unexpectedStoreRead 是一旦越界读取候选、成本或行情就会暴露的哨兵故障。
	unexpectedStoreRead := errors.New("超上限批量不得读取本地仓储")
	f.candidates.getErr = unexpectedStoreRead
	f.costs.getErr = unexpectedStoreRead
	f.samples.statsErr = unexpectedStoreRead
	f.liquidity.err = unexpectedStoreRead
	// candidateIDs 构造 101 个候选主键，超过单批硬上限一个。
	candidateIDs := make([]int64, 0, maxScreenBatchCandidates+1)
	// candidateID 是当前追加的候选主键，从 1 开始保证取值合法。
	for candidateID := int64(1); candidateID <= int64(maxScreenBatchCandidates+1); candidateID++ {
		candidateIDs = append(candidateIDs, candidateID)
	}
	// entries、err 保存超上限筛选结果与预期输入校验错误。
	entries, err := f.service.ScreenBatchEntries(context.Background(), 1, candidateIDs)
	// validationErr 用于确认错误类型是调用方输入非法而不是仓储故障。
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) || errors.Is(err, unexpectedStoreRead) || entries != nil {
		t.Fatalf("超上限必须返回本地校验错误且不得泄露仓储故障: entries=%+v err=%v", entries, err)
	}
	if f.candidates.updateCalls != 0 || f.samples.keywordStatsCalls != 0 || f.samples.categoryStatsCalls != 0 || f.liquidity.calls != 0 {
		t.Fatalf("超上限筛选必须零写回、零行情统计、零流动性读取: updates=%d keyword=%d category=%d liquidity=%d", f.candidates.updateCalls, f.samples.keywordStatsCalls, f.samples.categoryStatsCalls, f.liquidity.calls)
	}
}
