package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestResaleSaleReturnProfitHandlersContract 覆盖成交候选、成交登记、销售单列表、毛利汇总、压货提醒与退货对账七个端点的真实成功响应契约。
//
// 本场景必须在同一个真实 Router 上把七个端点全部跑到 2xx：登记成交、毛利核算与退货对账是同一条业务链，
// 拆开验证会让「成交金额只来自本地订单事实」与「退货损失与预期损耗不叠加」这两条唯一口径失去端到端证据。
// 本场景全程不发起任何平台请求：候选订单与上架时间都直接写入本地表，上架时间刻意不能从请求传入。
func TestResaleSaleReturnProfitHandlersContract(t *testing.T) {
	// srv、store、cleanup 分别是测试 HTTP 服务、测试数据库与资源释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树；session 是管理员会话。
	handler := srv.Router()
	// session 保存 loginHelper 的返回结果。
	session := loginHelper(t, handler)
	// ctx 是直接写入本地订单事实使用的无取消上下文。
	ctx := context.Background()

	// 成本参数：平台费率 1%、退货损耗 2%、默认卖出运费 0、默认目标毛利 0、压货阈值 7 天。
	// 压货阈值必须先保存，否则提醒关闭会返回空列表，本场景就无法验证非空压货响应。
	costBody := `{"platform_fee_bps":100,"return_loss_bps":200,"default_sell_shipping":"0.00",` +
		`"default_target_profit":"0.00","pressure_days":7}`
	// savedSettings 保存成本参数保存响应。
	savedSettings := resaleRequest(t, handler, session, http.MethodPut, "/api/v1/resale/cost-settings", []byte(costBody))
	// settings 保存落库后的成本参数。
	var settings resaleCostSettingsResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(savedSettings.Body.Bytes(), &settings); err != nil || savedSettings.Code != http.StatusOK ||
		settings.PressureDays != 7 {
		t.Fatalf("save cost settings status=%d body=%s", savedSettings.Code, savedSettings.Body.String())
	}

	// 采购单必须已上架且带齐上架连接键：候选按连接键反查订单，缺任一个都会返回 400 而不是空列表。
	// 买入价 100 元、买入运费 5 元、预期售价 180 元；成交 180 元时毛利 = 180 − 100 − 5 − 0 = 75 元。
	purchaseBody := `{"source_item_id":"src-1","source_url":"https://example.invalid/item","title":"二手显示器","category":"数码",` +
		`"condition_note":"屏幕无划痕","accessories":"原装线材","buy_price":"100.00","buy_shipping":"5.00",` +
		`"sell_shipping":"0.00","target_profit":"0.00","expected_price":"180.00","status":"listed",` +
		`"listed_cookie_id":"acc1","listed_item_id":"item-x","bought_at":1700000000}`
	// created 保存采购单创建响应。
	created := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/purchases", []byte(purchaseBody))
	// purchase 保存新建采购单响应。
	var purchase resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(created.Body.Bytes(), &purchase); err != nil || created.Code != http.StatusCreated || purchase.ID == 0 {
		t.Fatalf("create purchase status=%d body=%s", created.Code, created.Body.String())
	}
	// purchasePath 是目标采购单路径。
	purchasePath := "/api/v1/resale/purchases/" + itoa(purchase.ID)
	// listedAt 是本采购单的上架时间：20 天前，保证超过 7 天阈值。
	// 上架时间不能从请求传入，压货提醒要非空只能用 SQL 直接回写。
	listedAt := time.Now().Unix() - 20*86400
	// updateErr 保存回写上架时间的失败原因。
	if _, updateErr := store.DB.ExecContext(ctx, `UPDATE resale_purchases SET listed_at_unix = ? WHERE id = ?`,
		listedAt, purchase.ID); updateErr != nil {
		t.Fatalf("回写上架时间失败: %v", updateErr)
	}

	// 候选订单必须是本地订单表里的真实行：金额原文带货币符号，状态用平台数字码 2（归一后为 pending_ship）。
	// 刻意不设 deleted_at：候选查询要求订单未被软删除。
	// insertErr 保存写入候选订单的失败原因。
	if _, insertErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, item_id, buyer_id, quantity, amount, order_status, cookie_id, created_at)
		 VALUES ('ord-1','item-x','buyer-1','1','¥180.00','2','acc1','2026-06-28 10:00:00')`); insertErr != nil {
		t.Fatalf("写入候选订单失败: %v", insertErr)
	}

	// 候选列表必须给出这条订单：金额换算为 180.00、数量与时间保持订单原文、尚未登记。
	// candidates 保存成交候选列表响应。
	candidates := resaleRequest(t, handler, session, http.MethodGet, purchasePath+"/sale-candidates", nil)
	// candidateList 保存候选列表响应体的反序列化结果。
	var candidateList []resaleSaleCandidateResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(candidates.Body.Bytes(), &candidateList); err != nil || candidates.Code != http.StatusOK ||
		len(candidateList) != 1 {
		t.Fatalf("list sale candidates status=%d body=%s", candidates.Code, candidates.Body.String())
	}
	// candidate 是唯一一条候选订单。
	candidate := candidateList[0]
	if candidate.OrderID != "ord-1" || candidate.CookieID != "acc1" || candidate.ItemID != "item-x" ||
		candidate.Amount != "¥180.00" || candidate.AmountPrice != "180.00" || !candidate.AmountValid ||
		candidate.Quantity != "1" || candidate.OrderStatus != "pending_ship" || candidate.BuyerID != "buyer-1" ||
		candidate.AlreadyRegistered {
		t.Fatalf("成交候选字段不符合预期: %+v", candidate)
	}

	// 登记成交：请求体只给订单标识与成交时间，成交金额与数量由服务端从订单事实读取。
	// registered 保存成交登记响应。
	registered := resaleRequest(t, handler, session, http.MethodPost, purchasePath+"/sales",
		[]byte(`{"order_id":"ord-1","sold_at":1700000200}`))
	// sale 保存落库后的销售单。
	var sale resaleSaleResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(registered.Body.Bytes(), &sale); err != nil || registered.Code != http.StatusCreated || sale.ID == 0 {
		t.Fatalf("register sale status=%d body=%s", registered.Code, registered.Body.String())
	}
	if sale.PurchaseID != purchase.ID || sale.OrderID != "ord-1" || sale.CookieID != "acc1" || sale.ItemID != "item-x" ||
		sale.Amount != "180.00" || sale.Quantity != "1" || sale.OrderStatus != "pending_ship" || sale.Returned ||
		sale.SoldAt != 1700000200 {
		t.Fatalf("销售单落库结果不符合预期: %+v", sale)
	}

	// 登记成交必须把采购单改为已售；上架时间作为历史事实不得被状态改写覆盖。
	// fetched 保存登记后的采购单读取响应。
	fetched := resaleRequest(t, handler, session, http.MethodGet, purchasePath, nil)
	// soldPurchase 保存登记后的采购单。
	var soldPurchase resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(fetched.Body.Bytes(), &soldPurchase); err != nil || fetched.Code != http.StatusOK {
		t.Fatalf("get purchase status=%d body=%s", fetched.Code, fetched.Body.String())
	}
	if soldPurchase.Status != "sold" || soldPurchase.ListedAt != listedAt {
		t.Fatalf("登记成交必须改状态且保留上架时间: %+v", soldPurchase)
	}

	// 同一采购单登记成交后状态已改为已售，再次登记必然先被状态校验拦成 400。
	// 这条断言固定校验顺序：只有仍为已上架的采购单才会走到订单核对，订单唯一索引冲突在 HTTP 层不可达。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, purchasePath+"/sales",
		[]byte(`{"order_id":"ord-1","sold_at":1700000300}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("已售采购单再次登记 status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 销售单列表必须包含刚登记的这一条。
	// sales 保存销售单列表响应。
	sales := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/sales", nil)
	// saleList 保存销售单列表响应体的反序列化结果。
	var saleList []resaleSaleResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(sales.Body.Bytes(), &saleList); err != nil || sales.Code != http.StatusOK || len(saleList) != 1 {
		t.Fatalf("list sales status=%d body=%s", sales.Code, sales.Body.String())
	}
	if saleList[0].ID != sale.ID || saleList[0].Amount != "180.00" {
		t.Fatalf("销售单列表必须包含刚登记的记录: %+v", saleList[0])
	}

	// 毛利汇总：毛利 75.00、平台服务费 1.80、退货损耗 3.60、预估净利 69.60；无退货时实际损失 0、实际净利 73.20。
	// summary 保存毛利汇总响应。
	summary := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/profits/summary", nil)
	// profitSummary 保存毛利汇总响应体的反序列化结果。
	var profitSummary resaleProfitSummaryResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(summary.Body.Bytes(), &profitSummary); err != nil || summary.Code != http.StatusOK {
		t.Fatalf("summarize profits status=%d body=%s", summary.Code, summary.Body.String())
	}
	// totals 是全部成交与退货的汇总。
	totals := profitSummary.Totals
	if totals.SaleCount != 1 || totals.Gross != "75.00" || totals.PlatformFee != "1.80" || totals.ReturnLoss != "3.60" ||
		totals.EstimatedNet != "69.60" || totals.ActualLoss != "0.00" || totals.ActualNet != "73.20" {
		t.Fatalf("毛利汇总口径不符合预期: %+v", totals)
	}
	if profitSummary.Truncated || len(profitSummary.Warnings) != 0 || len(profitSummary.ByCategory) != 1 ||
		len(profitSummary.ByPurchase) != 1 || len(profitSummary.ByMonth) != 1 {
		t.Fatalf("毛利汇总聚合维度不符合预期: %+v", profitSummary)
	}
	// categoryRow 是唯一的类目行；purchaseRow 是唯一的批次行；monthRow 是唯一的月份行。
	categoryRow, purchaseRow, monthRow := profitSummary.ByCategory[0], profitSummary.ByPurchase[0], profitSummary.ByMonth[0]
	if categoryRow.Category != "数码" || categoryRow.Totals.ActualNet != "73.20" {
		t.Fatalf("类目行不符合预期: %+v", categoryRow)
	}
	if purchaseRow.PurchaseID != purchase.ID || purchaseRow.Title != "二手显示器" || purchaseRow.Category != "数码" ||
		!purchaseRow.CostKnown || purchaseRow.Totals.ActualNet != "73.20" {
		t.Fatalf("批次行不符合预期: %+v", purchaseRow)
	}
	if monthRow.Month != "2023-11" || monthRow.SaleCount != 1 || monthRow.Gross != "75.00" ||
		monthRow.PlatformFee != "1.80" || monthRow.ReturnLoss != "3.60" || monthRow.EstimatedNet != "69.60" {
		t.Fatalf("月份行不符合预期: %+v", monthRow)
	}

	// 压货提醒：已上架未售的采购单超过 7 天阈值才进入列表，已售出的那条必须被排除。
	// 第二条采购单刻意不登记成交，用于验证提醒只覆盖在售压货。
	// pressurePurchaseBody 是第二条采购单的请求体：上架账号与商品不同，避免与第一条的订单串。
	pressurePurchaseBody := strings.Replace(purchaseBody, `"listed_item_id":"item-x"`, `"listed_item_id":"item-y"`, 1)
	pressurePurchaseBody = strings.Replace(pressurePurchaseBody, `"title":"二手显示器"`, `"title":"二手显卡"`, 1)
	// pressureCreated 保存第二条采购单创建响应。
	pressureCreated := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/purchases", []byte(pressurePurchaseBody))
	// pressurePurchase 保存第二条采购单。
	var pressurePurchase resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(pressureCreated.Body.Bytes(), &pressurePurchase); err != nil || pressureCreated.Code != http.StatusCreated ||
		pressurePurchase.ID == 0 {
		t.Fatalf("create pressure purchase status=%d body=%s", pressureCreated.Code, pressureCreated.Body.String())
	}
	// updateErr 保存回写第二条采购单上架时间的失败原因。
	if _, updateErr := store.DB.ExecContext(ctx, `UPDATE resale_purchases SET listed_at_unix = ? WHERE id = ?`,
		listedAt, pressurePurchase.ID); updateErr != nil {
		t.Fatalf("回写第二条采购单上架时间失败: %v", updateErr)
	}

	// pressures 保存压货提醒列表响应。
	pressures := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/pressures", nil)
	// pressureList 保存压货提醒列表响应体的反序列化结果。
	var pressureList []resalePressureResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(pressures.Body.Bytes(), &pressureList); err != nil || pressures.Code != http.StatusOK ||
		len(pressureList) != 1 {
		t.Fatalf("list pressures status=%d body=%s", pressures.Code, pressures.Body.String())
	}
	// pressure 是唯一一条压货提醒。
	pressure := pressureList[0]
	if pressure.PurchaseID != pressurePurchase.ID || pressure.Title != "二手显卡" || pressure.Category != "数码" ||
		pressure.ListedCookieID != "acc1" || pressure.ListedItemID != "item-y" || pressure.ListedAt != listedAt {
		t.Fatalf("压货提醒归属不符合预期: %+v", pressure)
	}
	// 预期售价 180 元、每天下探 1%（180 分）、超出 13 天 → 下探 2340 分 = 23.40 元；建议价 156.60 元。
	// 压货天数按整日向下取整，当前时间与上架时间相差 20 天，允许 20 或 21 两种取值。
	if pressure.Advice.ThresholdDays != 7 || pressure.Advice.PressureDays < 20 || pressure.Advice.OverDays < 13 ||
		pressure.Advice.ExpectedPrice != "180.00" || pressure.Advice.SuggestedPrice != "156.60" ||
		pressure.Advice.ActualDrop != "23.40" || pressure.Advice.FloorPrice == "" || pressure.Advice.Reason == "" {
		t.Fatalf("压货建议不符合预期: %+v", pressure.Advice)
	}

	// 退货列表在追加之前必须是非 nil 的空数组：输出 null 会让前端把「没有退货」误渲染成读取失败。
	// returns 保存退货列表响应。
	returns := resaleRequest(t, handler, session, http.MethodGet, purchasePath+"/returns", nil)
	if returns.Code != http.StatusOK || strings.TrimSpace(returns.Body.String()) != "[]" {
		t.Fatalf("空退货列表必须输出 []: status=%d body=%s", returns.Code, returns.Body.String())
	}

	// 追加一条卖出退货：退款 10 元、实际损失 15 元、责任方为买家。
	// 实际损失必须由使用者填写：图片与文本判断不出货损，服务端不按退款金额推算。
	// returnAdded 保存退货追加响应。
	returnAdded := resaleRequest(t, handler, session, http.MethodPost, purchasePath+"/returns",
		[]byte(`{"sale_id":`+itoa(sale.ID)+`,"kind":"sell_return","responsibility":"buyer","refund":"10.00",`+
			`"actual_loss":"15.00","note":"买家以成色不符要求退货","occurred_at":1700000400}`))
	// returnRecord 保存落库后的退货记录。
	var returnRecord resaleReturnResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(returnAdded.Body.Bytes(), &returnRecord); err != nil || returnAdded.Code != http.StatusCreated ||
		returnRecord.ID == 0 {
		t.Fatalf("add return status=%d body=%s", returnAdded.Code, returnAdded.Body.String())
	}
	if returnRecord.PurchaseID != purchase.ID || returnRecord.SaleID != sale.ID || returnRecord.Kind != "sell_return" ||
		returnRecord.Responsibility != "buyer" || returnRecord.Refund != "10.00" || returnRecord.ActualLoss != "15.00" ||
		returnRecord.Note != "买家以成色不符要求退货" || returnRecord.OccurredAt != 1700000400 {
		t.Fatalf("退货记录落库结果不符合预期: %+v", returnRecord)
	}

	// 卖出退货必须标记销售单，但不改变采购单状态：货回到使用者手上，可以重新上架。
	// salesAfter 保存退货后的销售单列表响应。
	salesAfter := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/sales", nil)
	// saleListAfter 保存退货后的销售单列表。
	var saleListAfter []resaleSaleResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(salesAfter.Body.Bytes(), &saleListAfter); err != nil || salesAfter.Code != http.StatusOK ||
		len(saleListAfter) != 1 {
		t.Fatalf("list sales after return status=%d body=%s", salesAfter.Code, salesAfter.Body.String())
	}
	if !saleListAfter[0].Returned {
		t.Fatalf("卖出退货必须标记销售单: %+v", saleListAfter[0])
	}
	// fetchedAfter 保存退货后的采购单读取响应。
	fetchedAfter := resaleRequest(t, handler, session, http.MethodGet, purchasePath, nil)
	// purchaseAfter 保存退货后的采购单。
	var purchaseAfter resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(fetchedAfter.Body.Bytes(), &purchaseAfter); err != nil || fetchedAfter.Code != http.StatusOK {
		t.Fatalf("get purchase after return status=%d body=%s", fetchedAfter.Code, fetchedAfter.Body.String())
	}
	if purchaseAfter.Status != "sold" {
		t.Fatalf("卖出退货不得改变采购单状态: %+v", purchaseAfter)
	}

	// 退货列表必须包含刚追加的这一条。
	// returnsAfter 保存退货后的退货列表响应。
	returnsAfter := resaleRequest(t, handler, session, http.MethodGet, purchasePath+"/returns", nil)
	// returnList 保存退货后的退货列表。
	var returnList []resaleReturnResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(returnsAfter.Body.Bytes(), &returnList); err != nil || returnsAfter.Code != http.StatusOK ||
		len(returnList) != 1 {
		t.Fatalf("list returns after add status=%d body=%s", returnsAfter.Code, returnsAfter.Body.String())
	}
	if returnList[0].ID != returnRecord.ID || returnList[0].ActualLoss != "15.00" {
		t.Fatalf("退货列表必须包含刚追加的记录: %+v", returnList[0])
	}

	// 退货后的毛利口径：已退货成交不计入成交笔数与毛利，实际损失 15 元全额计入，实际净利为负。
	// 这条断言固定「预期损耗与实际损失不叠加」：预估净利与实际净利并列呈现，不得相加成同一个数。
	// summaryAfter 保存退货后的毛利汇总响应。
	summaryAfter := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/profits/summary", nil)
	// profitSummaryAfter 保存退货后的毛利汇总。
	var profitSummaryAfter resaleProfitSummaryResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(summaryAfter.Body.Bytes(), &profitSummaryAfter); err != nil || summaryAfter.Code != http.StatusOK {
		t.Fatalf("summarize profits after return status=%d body=%s", summaryAfter.Code, summaryAfter.Body.String())
	}
	// totalsAfter 是退货后的汇总。
	totalsAfter := profitSummaryAfter.Totals
	if totalsAfter.SaleCount != 0 || totalsAfter.Gross != "0.00" || totalsAfter.PlatformFee != "0.00" ||
		totalsAfter.ReturnLoss != "0.00" || totalsAfter.EstimatedNet != "0.00" || totalsAfter.ActualLoss != "15.00" ||
		totalsAfter.ActualNet != "-15.00" {
		t.Fatalf("退货后的毛利口径不符合预期: %+v", totalsAfter)
	}

	// 同一销售单只能登记一次卖出退货：重复登记会让同一笔损失在实际净利里被扣两次。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, purchasePath+"/returns",
		[]byte(`{"sale_id":`+itoa(sale.ID)+`,"kind":"sell_return","responsibility":"buyer","refund":"10.00",`+
			`"actual_loss":"15.00","note":"重复登记","occurred_at":1700000500}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("重复登记卖出退货 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 买入退款不能指定销售单：销售单主键必须是 0，否则语义自相矛盾。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, purchasePath+"/returns",
		[]byte(`{"sale_id":`+itoa(sale.ID)+`,"kind":"buy_refund","responsibility":"seller","refund":"10.00",`+
			`"actual_loss":"15.00","note":"买入退款","occurred_at":1700000600}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("买入退款指定销售单 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 金额格式错误必须在传输层就被拦成 400，不能让应用层拿到零值金额算出假损失。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, purchasePath+"/returns",
		[]byte(`{"sale_id":`+itoa(sale.ID)+`,"kind":"sell_return","responsibility":"buyer","refund":"1.234",`+
			`"actual_loss":"15.00","note":"金额格式","occurred_at":1700000700}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("三位小数退款金额 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 销售单不属于该采购单时必须拒绝：跨采购单退货会让实际损失记到别人头上。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost,
		"/api/v1/resale/purchases/"+itoa(pressurePurchase.ID)+"/returns",
		[]byte(`{"sale_id":`+itoa(sale.ID)+`,"kind":"sell_return","responsibility":"buyer","refund":"10.00",`+
			`"actual_loss":"15.00","note":"跨采购单","occurred_at":1700000800}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("跨采购单退货 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 订单不存在时必须返回 404，而不是把零值订单当成已成交。
	// 必须用仍为已上架的采购单：已售采购单会先被状态校验拦成 400，到不了订单核对。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost,
		"/api/v1/resale/purchases/"+itoa(pressurePurchase.ID)+"/sales",
		[]byte(`{"order_id":"ord-missing","sold_at":1700000900}`)); rec.Code != http.StatusNotFound {
		t.Fatalf("登记不存在的订单 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 订单连接键与采购单上架信息不一致时必须拒绝：登记到别的商品上会让毛利算到错误的批次头上。
	// 压货采购单上架的是 item-y，而 ord-1 属于 item-x。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost,
		"/api/v1/resale/purchases/"+itoa(pressurePurchase.ID)+"/sales",
		[]byte(`{"order_id":"ord-1","sold_at":1700000900}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("登记连接键不一致的订单 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 未付款订单必须返回 409：登记它们会让毛利成为假账，状态冲突与输入错误必须分开。
	// 未付款订单刻意使用平台数字码 1（归一后为 processing）。
	// insertErr 保存写入未付款订单的失败原因。
	if _, insertErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, item_id, buyer_id, quantity, amount, order_status, cookie_id, created_at)
		 VALUES ('ord-unpaid','item-y','buyer-2','1','¥180.00','1','acc1','2026-06-28 11:00:00')`); insertErr != nil {
		t.Fatalf("写入未付款订单失败: %v", insertErr)
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost,
		"/api/v1/resale/purchases/"+itoa(pressurePurchase.ID)+"/sales",
		[]byte(`{"order_id":"ord-unpaid","sold_at":1700000950}`)); rec.Code != http.StatusConflict {
		t.Fatalf("登记未付款订单 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 压货采购单没有被任何成交改动：三条失败的登记都不得留下销售单，也不得改它的状态。
	// pressureFetched 保存压货采购单读取响应。
	pressureFetched := resaleRequest(t, handler, session, http.MethodGet,
		"/api/v1/resale/purchases/"+itoa(pressurePurchase.ID), nil)
	// pressurePurchaseAfter 保存三条失败登记后的压货采购单。
	var pressurePurchaseAfter resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(pressureFetched.Body.Bytes(), &pressurePurchaseAfter); err != nil || pressureFetched.Code != http.StatusOK {
		t.Fatalf("get pressure purchase status=%d body=%s", pressureFetched.Code, pressureFetched.Body.String())
	}
	if pressurePurchaseAfter.Status != "listed" || pressurePurchaseAfter.ListedAt != listedAt {
		t.Fatalf("失败的登记不得改动采购单: %+v", pressurePurchaseAfter)
	}
	// salesFinal 保存全部失败登记之后的销售单列表响应。
	salesFinal := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/sales", nil)
	// saleListFinal 保存全部失败登记之后的销售单列表。
	var saleListFinal []resaleSaleResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(salesFinal.Body.Bytes(), &saleListFinal); err != nil || salesFinal.Code != http.StatusOK ||
		len(saleListFinal) != 1 || saleListFinal[0].ID != sale.ID {
		t.Fatalf("失败的登记不得留下销售单: status=%d body=%s", salesFinal.Code, salesFinal.Body.String())
	}
	// 采购单不存在时四个带路径主键的端点都必须返回 404。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/purchases/999999/sale-candidates", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("读取不存在采购单的成交候选 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/purchases/999999/returns", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("读取不存在采购单的退货记录 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/purchases/999999/returns",
		[]byte(`{"kind":"buy_refund","responsibility":"seller","refund":"10.00","actual_loss":"15.00","note":"不存在","occurred_at":1700001000}`)); rec.Code != http.StatusNotFound {
		t.Fatalf("给不存在采购单追加退货 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/purchases/999999/sales",
		[]byte(`{"order_id":"ord-1","sold_at":1700001100}`)); rec.Code != http.StatusNotFound {
		t.Fatalf("给不存在采购单登记成交 status=%d body=%s", rec.Code, rec.Body.String())
	}
}
