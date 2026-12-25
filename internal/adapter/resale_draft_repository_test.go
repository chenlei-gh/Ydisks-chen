package adapter

import (
	"context"
	"errors"
	"reflect"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// adapterSampleDraftLocation 返回一个八字段齐全的应用发货地，用于验证 location_json 的往返保真。
// 经纬度使用十进制度，与应用模型单位一致，往返过程中不应出现任何换算或精度丢失。
func adapterSampleDraftLocation() *resaleapp.DraftLocation {
	return &resaleapp.DraftLocation{
		Area: "余杭区", City: "杭州市", DivisionID: "330110",
		Longitude: 120.0087, Latitude: 30.2741,
		POIID: "B000A7BM4H", POIName: "未来科技城", Province: "浙江省",
	}
}

// adapterSampleDraft 返回一条字段齐全的应用层上架草稿。
// 主键与发布结果由调用方按需补齐；状态固定为 draft，表示尚未发布、仍可编辑。
func adapterSampleDraft(userID, purchaseID int64) resaleapp.Draft {
	return resaleapp.Draft{
		UserID: userID, PurchaseID: purchaseID, ListedCookieID: "acc1",
		Title: "二手显示器 24 寸", Description: "自用一年，屏幕无划痕，附原装线。",
		PriceCents: 18000, OriginalPriceCents: 25000, Quantity: 1,
		PostageMode: "free", PostageCents: 0, Location: adapterSampleDraftLocation(),
		CatID: "cat-1", CatName: "电脑整机", ChannelCatID: "ch-1", TBCatID: "tb-1",
		ImageIDs: []int64{5, 6}, Status: "draft",
		CreatedAtUnix: 1700000100, UpdatedAtUnix: 1700000200,
	}
}

// requireResaleDraftEqual 断言一条应用层草稿与期望值逐字段一致。
// 草稿含发货地指针与实拍图主键切片，结构体本身不可直接比较，因此必须深度比较；
// got 是实际读回的草稿，want 是写入时的原始草稿，任何差异都表示往返丢字段或次序错乱。
func requireResaleDraftEqual(t *testing.T, got, want resaleapp.Draft) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("草稿与写入值不一致:\n got=%+v\nwant=%+v", got, want)
	}
}

// TestResaleDraftRepositoryRejectsUninitializedStore 验证未装配或空指针时所有方法都拒绝，不触碰数据库。
func TestResaleDraftRepositoryRejectsUninitializedStore(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// cases 是「名称、仓储实例」组合，覆盖空指针、空 store 与缺失表入口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repository 是待测仓储实例。
		repository *ResaleDraftRepository
	}{
		{name: "空指针仓储", repository: nil},
		{name: "空 store", repository: NewResaleDraftRepository(nil)},
		{name: "store 缺少表入口", repository: NewResaleDraftRepository(&db.Store{})},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// repository 是当前待测仓储。
			repository := testCase.repository
			// list、listErr 保存列表结果与失败原因。
			if list, listErr := repository.List(ctx, 1); listErr == nil || list != nil {
				t.Fatalf("List 应拒绝，got %+v err=%v", list, listErr)
			}
			// got、getErr 保存单条读取结果与失败原因。
			if got, getErr := repository.Get(ctx, 1, 1); getErr == nil || got.ID != 0 {
				t.Fatalf("Get 应拒绝，got %+v err=%v", got, getErr)
			}
			// id、createErr 保存写入结果与失败原因。
			if id, createErr := repository.Create(ctx, adapterSampleDraft(1, 1)); createErr == nil || id != 0 {
				t.Fatalf("Create 应拒绝，got id=%d err=%v", id, createErr)
			}
			// updateErr 保存更新失败原因。
			if updateErr := repository.Update(ctx, adapterSampleDraft(1, 1)); updateErr == nil {
				t.Fatalf("Update 应拒绝，got err=%v", updateErr)
			}
			// deleteErr 保存删除失败原因。
			if deleteErr := repository.Delete(ctx, 1, 1); deleteErr == nil {
				t.Fatalf("Delete 应拒绝，got err=%v", deleteErr)
			}
		})
	}
}

// TestResaleDraftRepositoryRoundTrip 验证应用模型与数据库行之间的双向转换逐字段一致，
// 列表按创建时间倒序返回，且更新不会改写创建时间与归属用户——这两列是不可变事实，被改写等于允许伪造归属。
func TestResaleDraftRepositoryRoundTrip(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是草稿归属的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-draft-roundtrip")
	// repository 是待测适配器。
	repository := NewResaleDraftRepository(store)

	// older 是先写入的草稿，创建时间更早，列表里必须排在后面。
	older := adapterSampleDraft(userID, purchaseID)
	older.Title = "较早的草稿"
	older.CreatedAtUnix = 1700000100
	// newer 是后写入的草稿，创建时间更晚，列表里必须排在前面。
	newer := adapterSampleDraft(userID, purchaseID)
	newer.Title = "较晚的草稿"
	newer.CreatedAtUnix = 1700000200
	// olderID、olderErr 保存较早草稿的主键与写入失败原因。
	olderID, olderErr := repository.Create(ctx, older)
	if olderErr != nil || olderID == 0 {
		t.Fatalf("写入较早草稿失败: id=%d err=%v", olderID, olderErr)
	}
	// newerID、newerErr 保存较晚草稿的主键与写入失败原因。
	newerID, newerErr := repository.Create(ctx, newer)
	if newerErr != nil || newerID == 0 {
		t.Fatalf("写入较晚草稿失败: id=%d err=%v", newerID, newerErr)
	}
	older.ID, newer.ID = olderID, newerID

	// list、listErr 保存列表结果与失败原因。
	list, listErr := repository.List(ctx, userID)
	if listErr != nil || len(list) != 2 {
		t.Fatalf("列表应返回两条草稿: %+v err=%v", list, listErr)
	}
	requireResaleDraftEqual(t, list[0], newer)
	requireResaleDraftEqual(t, list[1], older)

	// got、getErr 保存单条读取结果与失败原因。
	got, getErr := repository.Get(ctx, userID, newerID)
	if getErr != nil {
		t.Fatalf("读取草稿失败: err=%v", getErr)
	}
	requireResaleDraftEqual(t, got, newer)

	// edited 是修改后的草稿：改标题、价格与状态，并刻意带上一个与库内不同的创建时间与归属用户，
	// 用于验证这两列确实被 db 层排除在可写字段之外。
	edited := newer
	edited.Title = "改价后的标题"
	edited.PriceCents = 19900
	edited.Status = "published"
	edited.PublishedItemID = "item-9"
	edited.PublishedItemURL = "https://example.test/item/9"
	edited.UpdatedAtUnix = 1700000900
	edited.CreatedAtUnix = 1
	edited.UserID = userID + 999
	// updateErr 保存更新失败原因；归属用户参与 WHERE 条件，因此这里必须失败而不是静默改写。
	if updateErr := repository.Update(ctx, edited); !errors.Is(updateErr, resaleapp.ErrDraftNotFound) {
		t.Fatalf("改写归属用户的更新必须映射为 ErrDraftNotFound，got err=%v", updateErr)
	}

	// editable 是保持归属用户不变、只改业务字段的草稿。
	editable := newer
	editable.Title = "改价后的标题"
	editable.PriceCents = 19900
	editable.Status = "published"
	editable.PublishedItemID = "item-9"
	editable.PublishedItemURL = "https://example.test/item/9"
	editable.UpdatedAtUnix = 1700000900
	editable.CreatedAtUnix = 1
	// editableErr 保存合法更新的失败原因。
	if editableErr := repository.Update(ctx, editable); editableErr != nil {
		t.Fatalf("更新草稿失败: err=%v", editableErr)
	}
	// afterUpdate、afterUpdateErr 保存更新后读回的草稿与失败原因。
	afterUpdate, afterUpdateErr := repository.Get(ctx, userID, newerID)
	if afterUpdateErr != nil {
		t.Fatalf("更新后读取草稿失败: err=%v", afterUpdateErr)
	}
	if afterUpdate.CreatedAtUnix != newer.CreatedAtUnix {
		t.Fatalf("创建时间是不可变事实，不得被更新改写: got=%d want=%d", afterUpdate.CreatedAtUnix, newer.CreatedAtUnix)
	}
	if afterUpdate.Title != editable.Title || afterUpdate.PriceCents != editable.PriceCents ||
		afterUpdate.Status != editable.Status || afterUpdate.PublishedItemID != editable.PublishedItemID ||
		afterUpdate.UpdatedAtUnix != editable.UpdatedAtUnix {
		t.Fatalf("业务字段未按更新写入: got=%+v want=%+v", afterUpdate, editable)
	}

	// deleteErr 保存删除失败原因。
	if deleteErr := repository.Delete(ctx, userID, olderID); deleteErr != nil {
		t.Fatalf("删除草稿失败: err=%v", deleteErr)
	}
	// _, removedErr 保存删除后再次读取的失败原因；必须映射为应用层「草稿不存在」。
	if _, removedErr := repository.Get(ctx, userID, olderID); !errors.Is(removedErr, resaleapp.ErrDraftNotFound) {
		t.Fatalf("删除后读取必须是 ErrDraftNotFound，got err=%v", removedErr)
	}
}

// TestResaleDraftRepositoryIsolatesUsers 验证读取、更新与删除都按用户隔离，
// 别人的草稿既列不出也改不了、删不掉。
func TestResaleDraftRepositoryIsolatesUsers(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、purchaseID 是草稿归属用户与对应采购单。
	ownerID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-draft-owner")
	// otherID 是另一个用户的主键，用于验证跨用户隔离。
	otherID := seedResaleAdapterUser(t, store, "resale-draft-other")
	// repository 是待测适配器。
	repository := NewResaleDraftRepository(store)
	// draftID、createErr 保存草稿主键与写入失败原因。
	draftID, createErr := repository.Create(ctx, adapterSampleDraft(ownerID, purchaseID))
	if createErr != nil || draftID == 0 {
		t.Fatalf("写入草稿失败: id=%d err=%v", draftID, createErr)
	}

	// otherList、otherListErr 保存他人视角下的列表与失败原因。
	if otherList, otherListErr := repository.List(ctx, otherID); otherListErr != nil || len(otherList) != 0 {
		t.Fatalf("他人不得列出本用户的草稿: %+v err=%v", otherList, otherListErr)
	}
	// _, otherGetErr 保存他人读取单条的失败原因；必须是不存在而不是成功。
	if _, otherGetErr := repository.Get(ctx, otherID, draftID); !errors.Is(otherGetErr, resaleapp.ErrDraftNotFound) {
		t.Fatalf("他人读取必须是 ErrDraftNotFound，got err=%v", otherGetErr)
	}
	// foreign 是他人视角下的更新请求，归属用户改成他人；db 层 WHERE 条件不匹配，必须失败。
	foreign := adapterSampleDraft(otherID, purchaseID)
	foreign.ID = draftID
	// foreignErr 保存他人更新本用户草稿的失败原因。
	if foreignErr := repository.Update(ctx, foreign); !errors.Is(foreignErr, resaleapp.ErrDraftNotFound) {
		t.Fatalf("他人更新必须是 ErrDraftNotFound，got err=%v", foreignErr)
	}
	// foreignDeleteErr 保存他人删除的失败原因。
	if foreignDeleteErr := repository.Delete(ctx, otherID, draftID); !errors.Is(foreignDeleteErr, resaleapp.ErrDraftNotFound) {
		t.Fatalf("他人删除必须是 ErrDraftNotFound，got err=%v", foreignDeleteErr)
	}
	// ownerGot、ownerGetErr 保存归属用户仍然能读回草稿的证据。
	if ownerGot, ownerGetErr := repository.Get(ctx, ownerID, draftID); ownerGetErr != nil || ownerGot.ID != draftID {
		t.Fatalf("归属用户必须仍能读到自己的草稿: got=%+v err=%v", ownerGot, ownerGetErr)
	}
}

// TestResaleDraftRepositoryMapsNotFound 验证「草稿不存在」被映射为应用层语义错误，
// 而空列表返回空切片而不是 nil——「还没有草稿」是正常状态，不能与读取失败混淆。
func TestResaleDraftRepositoryMapsNotFound(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是尚无任何草稿的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-draft-missing")
	// repository 是待测适配器。
	repository := NewResaleDraftRepository(store)

	// list、listErr 保存空列表与失败原因。
	list, listErr := repository.List(ctx, userID)
	if listErr != nil || list == nil || len(list) != 0 {
		t.Fatalf("没有草稿时必须返回空切片而不是 nil: list=%v err=%v", list, listErr)
	}
	// _, getErr 保存读取不存在草稿的失败原因。
	if _, getErr := repository.Get(ctx, userID, 4242); !errors.Is(getErr, resaleapp.ErrDraftNotFound) {
		t.Fatalf("读取不存在草稿必须是 ErrDraftNotFound，got err=%v", getErr)
	}
	// missing 是主键不存在的更新请求。
	missing := adapterSampleDraft(userID, purchaseID)
	missing.ID = 4242
	// missingErr 保存更新不存在草稿的失败原因。
	if missingErr := repository.Update(ctx, missing); !errors.Is(missingErr, resaleapp.ErrDraftNotFound) {
		t.Fatalf("更新不存在草稿必须是 ErrDraftNotFound，got err=%v", missingErr)
	}
	// deleteErr 保存删除不存在草稿的失败原因。
	if deleteErr := repository.Delete(ctx, userID, 4242); !errors.Is(deleteErr, resaleapp.ErrDraftNotFound) {
		t.Fatalf("删除不存在草稿必须是 ErrDraftNotFound，got err=%v", deleteErr)
	}
}

// TestResaleDraftRepositoryKeepsEmptyLocationAndImages 验证「尚未填写发货地」与「尚未选图」
// 在库里分别落成空串，读回时分别是 nil 与空切片：草稿允许先保存再补齐，发布时才强制要求齐全。
func TestResaleDraftRepositoryKeepsEmptyLocationAndImages(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是草稿归属的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-draft-empty")
	// repository 是待测适配器。
	repository := NewResaleDraftRepository(store)
	// draft 是既没有发货地也没有实拍图的草稿。
	draft := adapterSampleDraft(userID, purchaseID)
	draft.Location = nil
	draft.ImageIDs = nil
	// draftID、createErr 保存草稿主键与写入失败原因。
	draftID, createErr := repository.Create(ctx, draft)
	if createErr != nil || draftID == 0 {
		t.Fatalf("写入草稿失败: id=%d err=%v", draftID, createErr)
	}

	// row、rowErr 保存绕过适配器直接读回的数据库行与失败原因。
	row, rowErr := store.ResaleDrafts.Get(ctx, userID, draftID)
	if rowErr != nil {
		t.Fatalf("读取数据库行失败: err=%v", rowErr)
	}
	if row.LocationJSON != "" || row.ImageIDsJSON != "" {
		t.Fatalf("未填写发货地与未选图必须落成空串: location=%q images=%q", row.LocationJSON, row.ImageIDsJSON)
	}

	// got、getErr 保存读回的应用草稿与失败原因。
	got, getErr := repository.Get(ctx, userID, draftID)
	if getErr != nil {
		t.Fatalf("读取草稿失败: err=%v", getErr)
	}
	if got.Location != nil {
		t.Fatalf("未填写发货地必须读回 nil，got %+v", got.Location)
	}
	if got.ImageIDs == nil || len(got.ImageIDs) != 0 {
		t.Fatalf("未选图必须读回空切片而不是 nil: %v", got.ImageIDs)
	}
}

// TestResaleDraftRepositoryRejectsCorruptedLocation 验证发货地文本损坏时读取必须报错，
// 不得静默回退 nil：回退会让一条已经填好发货地的草稿在发布时才报「必须选择发货地」，
// 使用者会以为是自己漏填，实际是数据已损坏。
func TestResaleDraftRepositoryRejectsCorruptedLocation(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是草稿归属的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-draft-corrupt-location")
	// repository 是待测适配器。
	repository := NewResaleDraftRepository(store)
	// sample 是用于取字段的样例草稿。
	sample := adapterSampleDraft(userID, purchaseID)
	// draftID、createErr 保存绕过适配器直接写入损坏 JSON 的草稿主键与失败原因。
	draftID, createErr := store.ResaleDrafts.Create(ctx, db.ResaleDraft{
		UserID: userID, PurchaseID: purchaseID, ListedCookieID: sample.ListedCookieID,
		Title: sample.Title, Description: sample.Description, PriceCents: sample.PriceCents,
		Quantity: sample.Quantity, PostageMode: sample.PostageMode, LocationJSON: "{oops",
		Status: sample.Status, CreatedAtUnix: sample.CreatedAtUnix, UpdatedAtUnix: sample.UpdatedAtUnix,
	})
	if createErr != nil || draftID == 0 {
		t.Fatalf("写入损坏草稿失败: id=%d err=%v", draftID, createErr)
	}

	// list、listErr 保存列表结果与失败原因；任一行损坏都必须整体失败。
	if list, listErr := repository.List(ctx, userID); listErr == nil || list != nil {
		t.Fatalf("损坏的发货地必须让 List 报错，got %+v err=%v", list, listErr)
	}
	// got、getErr 保存单条读取结果与失败原因；不得被误映射成「草稿不存在」。
	got, getErr := repository.Get(ctx, userID, draftID)
	if getErr == nil || errors.Is(getErr, resaleapp.ErrDraftNotFound) || got.ID != 0 {
		t.Fatalf("损坏的发货地必须让 Get 报原始错误，got %+v err=%v", got, getErr)
	}
}

// TestResaleDraftRepositoryRejectsCorruptedImageIDs 验证实拍图主键集合损坏时读取必须报错，
// 草稿与验货共用同一套编解码，因此口径必须与验货一致：静默回退空集合等于抹掉已选好的实拍图。
func TestResaleDraftRepositoryRejectsCorruptedImageIDs(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是草稿归属的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-draft-corrupt-images")
	// repository 是待测适配器。
	repository := NewResaleDraftRepository(store)
	// sample 是用于取字段的样例草稿。
	sample := adapterSampleDraft(userID, purchaseID)
	// draftID、createErr 保存绕过适配器直接写入损坏 JSON 的草稿主键与失败原因。
	draftID, createErr := store.ResaleDrafts.Create(ctx, db.ResaleDraft{
		UserID: userID, PurchaseID: purchaseID, ListedCookieID: sample.ListedCookieID,
		Title: sample.Title, Description: sample.Description, PriceCents: sample.PriceCents,
		Quantity: sample.Quantity, PostageMode: sample.PostageMode, ImageIDsJSON: "[1,",
		Status: sample.Status, CreatedAtUnix: sample.CreatedAtUnix, UpdatedAtUnix: sample.UpdatedAtUnix,
	})
	if createErr != nil || draftID == 0 {
		t.Fatalf("写入损坏草稿失败: id=%d err=%v", draftID, createErr)
	}

	// list、listErr 保存列表结果与失败原因。
	if list, listErr := repository.List(ctx, userID); listErr == nil || list != nil {
		t.Fatalf("损坏的图片主键集合必须让 List 报错，got %+v err=%v", list, listErr)
	}
	// got、getErr 保存单条读取结果与失败原因。
	got, getErr := repository.Get(ctx, userID, draftID)
	if getErr == nil || errors.Is(getErr, resaleapp.ErrDraftNotFound) || got.ID != 0 {
		t.Fatalf("损坏的图片主键集合必须让 Get 报原始错误，got %+v err=%v", got, getErr)
	}
}

// TestResaleDraftRepositoryPropagatesDatabaseErrors 验证数据库关闭后错误原样传播，
// 不被映射成「草稿不存在」——否则调用方会按「草稿不存在」去重新创建，等于用一条空草稿顶掉真实数据。
func TestResaleDraftRepositoryPropagatesDatabaseErrors(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是草稿归属的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-draft-closed")
	// repository 是待测适配器。
	repository := NewResaleDraftRepository(store)
	// sample 是用于取字段的样例草稿。
	sample := adapterSampleDraft(userID, purchaseID)
	// draftID、createErr 保存写入结果与失败原因。
	draftID, createErr := repository.Create(ctx, sample)
	if createErr != nil || draftID == 0 {
		t.Fatalf("Create: id=%d err=%v", draftID, createErr)
	}
	sample.ID = draftID
	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// list、listErr 保存列表结果与失败原因。
	if list, listErr := repository.List(ctx, userID); listErr == nil || list != nil {
		t.Fatalf("关闭后 List 应报错，got %+v err=%v", list, listErr)
	}
	// got、getErr 保存单条读取结果与失败原因；连接错误不得被误映射成「不存在」。
	got, getErr := repository.Get(ctx, userID, draftID)
	if getErr == nil || errors.Is(getErr, resaleapp.ErrDraftNotFound) || got.ID != 0 {
		t.Fatalf("关闭后 Get 应传播原始错误，got %+v err=%v", got, getErr)
	}
	// updateErr 保存关闭后更新的失败原因。
	if updateErr := repository.Update(ctx, sample); updateErr == nil || errors.Is(updateErr, resaleapp.ErrDraftNotFound) {
		t.Fatalf("关闭后 Update 应传播原始错误，got err=%v", updateErr)
	}
	// deleteErr 保存关闭后删除的失败原因。
	if deleteErr := repository.Delete(ctx, userID, draftID); deleteErr == nil || errors.Is(deleteErr, resaleapp.ErrDraftNotFound) {
		t.Fatalf("关闭后 Delete 应传播原始错误，got err=%v", deleteErr)
	}
	// newID、newCreateErr 保存关闭后写入的结果与失败原因。
	if newID, newCreateErr := repository.Create(ctx, adapterSampleDraft(userID, purchaseID)); newCreateErr == nil || newID != 0 {
		t.Fatalf("关闭后 Create 应报错，got id=%d err=%v", newID, newCreateErr)
	}
}

// TestEncodeDecodeResaleDraftLocation 验证发货地的持久化编解码口径：
// nil 与空串同义、八字段往返保真、损坏文本必须报错而不是回退 nil。
func TestEncodeDecodeResaleDraftLocation(t *testing.T) {
	// emptyEncoded、emptyEncodeErr 保存 nil 发货地的编码结果与失败原因。
	emptyEncoded, emptyEncodeErr := encodeResaleDraftLocation(nil)
	if emptyEncodeErr != nil || emptyEncoded != "" {
		t.Fatalf("nil 发货地必须编码为空串: %q err=%v", emptyEncoded, emptyEncodeErr)
	}
	// emptyDecoded、emptyDecodeErr 保存空串的解码结果与失败原因。
	emptyDecoded, emptyDecodeErr := decodeResaleDraftLocation("")
	if emptyDecodeErr != nil || emptyDecoded != nil {
		t.Fatalf("空串必须解码为 nil: %+v err=%v", emptyDecoded, emptyDecodeErr)
	}

	// want 是待往返的发货地，八个字段都必须原样还原。
	want := adapterSampleDraftLocation()
	// encoded、encodeErr 保存编码结果与失败原因。
	encoded, encodeErr := encodeResaleDraftLocation(want)
	if encodeErr != nil || encoded == "" {
		t.Fatalf("编码失败: %q err=%v", encoded, encodeErr)
	}
	// got、decodeErr 保存解码结果与失败原因。
	got, decodeErr := decodeResaleDraftLocation(encoded)
	if decodeErr != nil {
		t.Fatalf("解码失败: err=%v", decodeErr)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("往返必须逐字段保真:\n got=%+v\nwant=%+v", got, want)
	}

	// _, corruptErr 保存损坏文本的解码失败原因；必须报错而不是回退 nil。
	if _, corruptErr := decodeResaleDraftLocation("{oops"); corruptErr == nil {
		t.Fatal("损坏文本必须报错而不是回退 nil")
	}
	// _, arrayErr 保存数组形状的解码失败原因；列语义是单个发货地对象，数组形状属于损坏。
	if _, arrayErr := decodeResaleDraftLocation(`[{"area":"余杭区"}]`); arrayErr == nil {
		t.Fatal("数组形状必须报错，列语义是单个发货地对象")
	}
}

// TestResaleDraftRepositoryRoundTripsWriteDegradedReason 验证写稿降级原因这一持久化列的往返契约：
// 含中文与标点的原因逐字落库并读回、Update 能改成另一条原因、未降级时保持空串而不被改写，
// 且他人的草稿连同降级原因一起读不到。降级原因是使用者判断「标题描述是否由 AI 生成」的唯一依据，
// 往返丢字会让使用者误以为文案来自 AI。
func TestResaleDraftRepositoryRoundTripsWriteDegradedReason(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是草稿归属的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-draft-degraded")
	// otherID 是另一个用户的主键，用于验证降级原因不会跨用户泄漏。
	otherID := seedResaleAdapterUser(t, store, "resale-draft-degraded-other")
	// repository 是待测适配器。
	repository := NewResaleDraftRepository(store)

	// degraded 是带降级原因的草稿；原因含中文与等号，逐字往返才能证明该列没有被截断或转义。
	degraded := adapterSampleDraft(userID, purchaseID)
	degraded.WriteDegradedReason = "写稿失败：上游接口返回 401，api_key=***"
	// degradedID、degradedErr 保存带原因草稿的主键与写入失败原因。
	degradedID, degradedErr := repository.Create(ctx, degraded)
	if degradedErr != nil || degradedID == 0 {
		t.Fatalf("写入带降级原因的草稿失败: id=%d err=%v", degradedID, degradedErr)
	}
	degraded.ID = degradedID
	// got、getErr 保存读回的草稿与失败原因。
	got, getErr := repository.Get(ctx, userID, degradedID)
	if getErr != nil {
		t.Fatalf("读取草稿失败: err=%v", getErr)
	}
	requireResaleDraftEqual(t, got, degraded)

	// rewritten 是把降级原因改成另一条文案的草稿；其余字段保持不变，以便确认只有该列被改写。
	rewritten := degraded
	rewritten.WriteDegradedReason = "写稿失败：AI 未配置，已使用调用方兜底文案"
	// rewriteErr 保存更新失败原因。
	if rewriteErr := repository.Update(ctx, rewritten); rewriteErr != nil {
		t.Fatalf("更新降级原因失败: err=%v", rewriteErr)
	}
	// afterUpdate、afterUpdateErr 保存更新后读回的草稿与失败原因。
	afterUpdate, afterUpdateErr := repository.Get(ctx, userID, degradedID)
	if afterUpdateErr != nil {
		t.Fatalf("更新后读取草稿失败: err=%v", afterUpdateErr)
	}
	requireResaleDraftEqual(t, afterUpdate, rewritten)

	// clean 是未降级的草稿；原因为空串，读回必须仍是空串，而不是被 NULL 或默认值改成别的值。
	clean := adapterSampleDraft(userID, purchaseID)
	// cleanID、cleanErr 保存未降级草稿的主键与写入失败原因。
	cleanID, cleanErr := repository.Create(ctx, clean)
	if cleanErr != nil || cleanID == 0 {
		t.Fatalf("写入未降级草稿失败: id=%d err=%v", cleanID, cleanErr)
	}
	clean.ID = cleanID
	// cleanGot、cleanGetErr 保存未降级草稿的读回结果与失败原因。
	cleanGot, cleanGetErr := repository.Get(ctx, userID, cleanID)
	if cleanGetErr != nil {
		t.Fatalf("读取未降级草稿失败: err=%v", cleanGetErr)
	}
	requireResaleDraftEqual(t, cleanGot, clean)

	// _, foreignErr 保存他人读取带降级原因草稿的失败原因；降级原因属于他人草稿事实，不得泄漏。
	if _, foreignErr := repository.Get(ctx, otherID, degradedID); !errors.Is(foreignErr, resaleapp.ErrDraftNotFound) {
		t.Fatalf("他人读取必须是 ErrDraftNotFound，got err=%v", foreignErr)
	}
}
