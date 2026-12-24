package adapter

import (
	"context"
	"errors"
	"reflect"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// seedResaleAdapterPurchase 在适配器测试库里创建用户与一条采购单，返回用户主键与采购单主键。
// 验货记录对采购单有外键约束，必须先有真实采购单才能写入验货记录。
func seedResaleAdapterPurchase(t *testing.T, store *db.Store, username string) (int64, int64) {
	t.Helper()
	// userID 是采购单归属用户。
	userID := seedResaleAdapterUser(t, store, username)
	// purchaseID、createErr 保存新采购单主键与写入失败原因。
	purchaseID, createErr := NewResaleRepository(store).Create(context.Background(), adapterSamplePurchase(userID))
	if createErr != nil || purchaseID == 0 {
		t.Fatalf("创建采购单失败: id=%d err=%v", purchaseID, createErr)
	}
	return userID, purchaseID
}

// adapterSampleInspection 返回一条字段齐全的应用层验货记录；主键由调用方按需补齐。
func adapterSampleInspection(userID, purchaseID int64, result string) resaleapp.Inspection {
	return resaleapp.Inspection{
		UserID: userID, PurchaseID: purchaseID, Result: result, Unboxed: true,
		Accessories: "原装充电器、包装盒", SerialNo: "SN-0001", FlawNote: "边框有一处磕碰",
		ImageIDs: []int64{11, 12, 13}, InspectedAtUnix: 1700000000, CreatedAtUnix: 1700000100,
	}
}

// requireResaleInspectionEqual 断言一条应用层验货记录与期望值逐字段一致。
// 验货记录含图片主键切片，结构体本身不可直接比较，因此必须深度比较；
// got 是实际读回或转换出的记录，want 是写入时的原始记录，差异即表示往返丢字段或次序错乱。
func requireResaleInspectionEqual(t *testing.T, got, want resaleapp.Inspection) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("验货记录与写入值不一致:\n got=%+v\nwant=%+v", got, want)
	}
}

// TestResaleInspectionRepositoryRejectsUninitializedStore 验证未装配或空指针时所有方法都拒绝，不触碰数据库。
func TestResaleInspectionRepositoryRejectsUninitializedStore(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// cases 是「名称、仓储实例」组合，覆盖空指针、空 store 与缺失表入口三种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// repository 是待测仓储实例。
		repository *ResaleInspectionRepository
	}{
		{name: "空指针仓储", repository: nil},
		{name: "空 store", repository: NewResaleInspectionRepository(nil)},
		{name: "store 缺少表入口", repository: NewResaleInspectionRepository(&db.Store{})},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// repository 是当前待测仓储。
			repository := testCase.repository
			// list、listErr 保存列表结果与失败原因。
			if list, listErr := repository.List(ctx, 1, 1); listErr == nil || list != nil {
				t.Fatalf("List 应拒绝，got %+v err=%v", list, listErr)
			}
			// latest、latestErr 保存最新一条读取结果与失败原因。
			if latest, latestErr := repository.Latest(ctx, 1, 1); latestErr == nil || latest.ID != 0 {
				t.Fatalf("Latest 应拒绝，got %+v err=%v", latest, latestErr)
			}
			// id、createErr 保存写入结果与失败原因。
			if id, createErr := repository.Create(ctx, adapterSampleInspection(1, 1, "pass")); createErr == nil || id != 0 {
				t.Fatalf("Create 应拒绝，got id=%d err=%v", id, createErr)
			}
		})
	}
}

// TestResaleInspectionRepositoryRoundTrip 验证应用模型与数据库行之间的双向转换逐字段一致，
// 且列表按写入顺序返回、最新一条就是最后写入的那条——门禁只读最新一条，次序错乱会让门禁读到过期结论。
func TestResaleInspectionRepositoryRoundTrip(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是验货记录归属的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-inspection-roundtrip")
	// repository 是待测适配器。
	repository := NewResaleInspectionRepository(store)

	// first 是先写入的不通过记录，序列号单独标注以便与第二条区分。
	first := adapterSampleInspection(userID, purchaseID, "fail")
	first.SerialNo = "SN-FAIL"
	// second 是后写入的通过记录，只附一张实拍图；门禁必须以第二条为准。
	second := adapterSampleInspection(userID, purchaseID, "pass")
	second.ImageIDs = []int64{21}
	// firstID、firstErr 保存第一条记录主键与写入失败原因。
	firstID, firstErr := repository.Create(ctx, first)
	if firstErr != nil || firstID == 0 {
		t.Fatalf("写入第一条验货记录失败: id=%d err=%v", firstID, firstErr)
	}
	// secondID、secondErr 保存第二条记录主键与写入失败原因。
	secondID, secondErr := repository.Create(ctx, second)
	if secondErr != nil || secondID == 0 {
		t.Fatalf("写入第二条验货记录失败: id=%d err=%v", secondID, secondErr)
	}
	first.ID, second.ID = firstID, secondID

	// list、listErr 保存列表结果与失败原因。
	list, listErr := repository.List(ctx, userID, purchaseID)
	if listErr != nil || len(list) != 2 {
		t.Fatalf("列表应按写入顺序返回两条: %+v err=%v", list, listErr)
	}
	requireResaleInspectionEqual(t, list[0], first)
	requireResaleInspectionEqual(t, list[1], second)
	// latest、latestErr 保存最新一条记录与失败原因。
	latest, latestErr := repository.Latest(ctx, userID, purchaseID)
	if latestErr != nil {
		t.Fatalf("读取最新一条失败: err=%v", latestErr)
	}
	requireResaleInspectionEqual(t, latest, second)
}

// TestResaleInspectionRepositoryIsolatesUsersAndPurchases 验证读取按用户与采购单双重隔离，
// 别人的采购单既列不出验货记录也读不到最新一条。
func TestResaleInspectionRepositoryIsolatesUsersAndPurchases(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、purchaseID 是记录归属用户与采购单。
	ownerID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-inspection-owner")
	// otherID 是另一个用户的主键，用于验证跨用户隔离。
	otherID := seedResaleAdapterUser(t, store, "resale-inspection-other")
	// repository 是待测适配器。
	repository := NewResaleInspectionRepository(store)
	// id、createErr 保存写入结果与失败原因。
	if id, createErr := repository.Create(ctx, adapterSampleInspection(ownerID, purchaseID, "pass")); createErr != nil || id == 0 {
		t.Fatalf("写入验货记录失败: id=%d err=%v", id, createErr)
	}

	// otherList、otherListErr 保存他人视角下的列表与失败原因。
	if otherList, otherListErr := repository.List(ctx, otherID, purchaseID); otherListErr != nil || len(otherList) != 0 {
		t.Fatalf("他人不得列出本采购单的验货记录: %+v err=%v", otherList, otherListErr)
	}
	// _, otherLatestErr 保存他人视角下读取最新一条的失败原因；必须是不存在而不是成功。
	if _, otherLatestErr := repository.Latest(ctx, otherID, purchaseID); !errors.Is(otherLatestErr, resaleapp.ErrInspectionNotFound) {
		t.Fatalf("他人读取最新一条必须是 ErrInspectionNotFound，got err=%v", otherLatestErr)
	}
	// _, otherPurchaseErr 保存同用户但不同采购单的读取失败原因。
	if _, otherPurchaseErr := repository.Latest(ctx, ownerID, purchaseID+999); !errors.Is(otherPurchaseErr, resaleapp.ErrInspectionNotFound) {
		t.Fatalf("其它采购单读取最新一条必须是 ErrInspectionNotFound，got err=%v", otherPurchaseErr)
	}
}

// TestResaleInspectionRepositoryMapsNotFound 验证「没有验货记录」被映射为应用层语义错误，
// 而空列表返回空切片而不是 nil——未验货是门禁的正常前置状态，不能与读取失败混淆。
func TestResaleInspectionRepositoryMapsNotFound(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是尚无任何验货记录的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-inspection-missing")
	// repository 是待测适配器。
	repository := NewResaleInspectionRepository(store)

	// latest、latestErr 保存读取结果与失败原因。
	latest, latestErr := repository.Latest(ctx, userID, purchaseID)
	if !errors.Is(latestErr, resaleapp.ErrInspectionNotFound) || latest.ID != 0 {
		t.Fatalf("Latest 应映射为 ErrInspectionNotFound，got %+v err=%v", latest, latestErr)
	}
	// list、listErr 保存空列表与失败原因。
	list, listErr := repository.List(ctx, userID, purchaseID)
	if listErr != nil || list == nil || len(list) != 0 {
		t.Fatalf("没有记录时必须返回空切片而不是 nil: list=%v err=%v", list, listErr)
	}
}

// TestResaleInspectionRepositoryRejectsCorruptedImageIDs 验证图片主键集合损坏时读取必须报错，
// 不得静默回退空集合：回退会把「验货时确实附了实拍证据」降级成「没有证据」，等于抹掉门禁前提。
func TestResaleInspectionRepositoryRejectsCorruptedImageIDs(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是验货记录归属的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-inspection-corrupt")
	// repository 是待测适配器。
	repository := NewResaleInspectionRepository(store)
	// id、createErr 保存绕过适配器直接写入损坏 JSON 的记录主键与失败原因。
	id, createErr := store.ResaleInspections.Create(ctx, db.ResaleInspection{
		UserID: userID, PurchaseID: purchaseID, Result: "pass", ImageIDsJSON: "{oops",
		InspectedAtUnix: 1700000000, CreatedAtUnix: 1700000100,
	})
	if createErr != nil || id == 0 {
		t.Fatalf("写入损坏记录失败: id=%d err=%v", id, createErr)
	}

	// list、listErr 保存列表结果与失败原因；任一行损坏都必须整体失败。
	if list, listErr := repository.List(ctx, userID, purchaseID); listErr == nil || list != nil {
		t.Fatalf("损坏的图片主键集合必须让 List 报错，got %+v err=%v", list, listErr)
	}
	// latest、latestErr 保存最新一条读取结果与失败原因；不得被误映射成「没有验货记录」。
	latest, latestErr := repository.Latest(ctx, userID, purchaseID)
	if latestErr == nil || errors.Is(latestErr, resaleapp.ErrInspectionNotFound) || latest.ID != 0 {
		t.Fatalf("损坏的图片主键集合必须让 Latest 报原始错误，got %+v err=%v", latest, latestErr)
	}
}

// TestResaleInspectionRepositoryPropagatesDatabaseErrors 验证数据库关闭后错误原样传播，
// 不被映射成「没有验货记录」——否则门禁会把基础设施故障当成正常状态放行。
func TestResaleInspectionRepositoryPropagatesDatabaseErrors(t *testing.T) {
	// store、cleanup 是临时库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID、purchaseID 是验货记录归属的用户与采购单。
	userID, purchaseID := seedResaleAdapterPurchase(t, store, "resale-inspection-closed")
	// repository 是待测适配器。
	repository := NewResaleInspectionRepository(store)
	// id、createErr 保存写入结果与失败原因。
	if id, createErr := repository.Create(ctx, adapterSampleInspection(userID, purchaseID, "pass")); createErr != nil || id == 0 {
		t.Fatalf("Create: id=%d err=%v", id, createErr)
	}
	// 提前关闭数据库，使后续调用全部命中连接错误。
	cleanup()

	// list、listErr 保存列表结果与失败原因。
	if list, listErr := repository.List(ctx, userID, purchaseID); listErr == nil || list != nil {
		t.Fatalf("关闭后 List 应报错，got %+v err=%v", list, listErr)
	}
	// latest、latestErr 保存最新一条读取结果与失败原因；连接错误不得被误映射成「不存在」。
	latest, latestErr := repository.Latest(ctx, userID, purchaseID)
	if latestErr == nil || errors.Is(latestErr, resaleapp.ErrInspectionNotFound) || latest.ID != 0 {
		t.Fatalf("关闭后 Latest 应传播原始错误，got %+v err=%v", latest, latestErr)
	}
	// newID、newCreateErr 保存关闭后写入的结果与失败原因。
	if newID, newCreateErr := repository.Create(ctx, adapterSampleInspection(userID, purchaseID, "pass")); newCreateErr == nil || newID != 0 {
		t.Fatalf("关闭后 Create 应报错，got id=%d err=%v", newID, newCreateErr)
	}
}

// TestEncodeDecodeResaleImageIDs 验证图片主键集合的持久化编解码口径：
// 空集合与空串同义、往返保序、损坏文本必须报错而不是回退空集合。
func TestEncodeDecodeResaleImageIDs(t *testing.T) {
	// emptyEncoded、emptyEncodeErr 保存空集合的编码结果与失败原因。
	emptyEncoded, emptyEncodeErr := encodeResaleImageIDs(nil)
	if emptyEncodeErr != nil || emptyEncoded != "" {
		t.Fatalf("空集合必须编码为空串: %q err=%v", emptyEncoded, emptyEncodeErr)
	}
	// emptyDecoded、emptyDecodeErr 保存空串的解码结果与失败原因。
	emptyDecoded, emptyDecodeErr := decodeResaleImageIDs("")
	if emptyDecodeErr != nil || emptyDecoded == nil || len(emptyDecoded) != 0 {
		t.Fatalf("空串必须解码为空切片而不是 nil: %v err=%v", emptyDecoded, emptyDecodeErr)
	}

	// want 是待往返的图片主键集合，顺序必须保持。
	want := []int64{7, 3, 9}
	// encoded、encodeErr 保存编码结果与失败原因。
	encoded, encodeErr := encodeResaleImageIDs(want)
	if encodeErr != nil || encoded == "" {
		t.Fatalf("编码失败: %q err=%v", encoded, encodeErr)
	}
	// got、decodeErr 保存解码结果与失败原因。
	got, decodeErr := decodeResaleImageIDs(encoded)
	if decodeErr != nil || len(got) != len(want) {
		t.Fatalf("解码失败: %v err=%v", got, decodeErr)
	}
	// index、wantID 保存当前下标与期望主键。
	for index, wantID := range want {
		if got[index] != wantID {
			t.Fatalf("往返必须保序: index=%d got=%d want=%d", index, got[index], wantID)
		}
	}

	// _, corruptErr 保存损坏文本的解码失败原因；必须报错而不是回退空集合。
	if _, corruptErr := decodeResaleImageIDs("[1,"); corruptErr == nil {
		t.Fatal("损坏文本必须报错而不是回退空集合")
	}
	// _, objectErr 保存对象形状的解码失败原因；列语义是裸数组，对象形状属于损坏。
	if _, objectErr := decodeResaleImageIDs(`{"ids":[1]}`); objectErr == nil {
		t.Fatal("对象形状必须报错，列语义是图片主键裸数组")
	}
}
