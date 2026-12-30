package adapter

import (
	"context"
	"errors"
	"sync"
	"testing"

	libraryapp "xianyu-go/internal/application/library"
	resaleapp "xianyu-go/internal/application/resale"
)

// errInspectionOwnershipReadFailed 是模拟归属判定读库失败的哨兵错误。
var errInspectionOwnershipReadFailed = errors.New("模拟图片归属读取失败")

// fakeResaleInspectionLibraryImageReader 是内存版图片元数据读取端口，按主键集合决定返回哪些行。
// 它刻意模拟底层行为：入参含重复主键时返回行也重复，缺失主键静默忽略而不报错。
type fakeResaleInspectionLibraryImageReader struct {
	// mu 保护全部字段；测试主协程与断言可能并发访问。
	mu sync.Mutex
	// calls 记录 GetMany 被调用的次数。
	calls int
	// gotUserIDs 按调用顺序记录收到的用户主键。
	gotUserIDs []int64
	// gotIDs 按调用顺序记录收到的图片主键切片。
	gotIDs [][]int64
	// owned 是该用户名下真实存在的图片主键集合；不在集合内的主键按「不存在」处理。
	owned map[int64]struct{}
	// readErr 非 nil 时每次调用都返回该错误，用于模拟读库故障。
	readErr error
}

// GetMany 按主键集合返回归属该用户的图片；入参含重复主键时返回行也重复。
func (f *fakeResaleInspectionLibraryImageReader) GetMany(_ context.Context, userID int64, ids []int64) ([]libraryapp.Image, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotUserIDs = append(f.gotUserIDs, userID)
	// snapshot 是本次收到的图片主键副本，避免调用方后续修改入参影响断言。
	snapshot := append([]int64(nil), ids...)
	f.gotIDs = append(f.gotIDs, snapshot)
	if f.readErr != nil {
		return nil, f.readErr
	}
	// images 保存按入参顺序命中的图片；重复入参对应重复行，与底层逐 id 查询一致。
	images := make([]libraryapp.Image, 0, len(ids))
	// id 是当前遍历的请求主键。
	for _, id := range ids {
		// ok 表示该主键是否在该用户名下的归属集合中；不归属的图片不得出现在返回行里。
		if _, ok := f.owned[id]; ok {
			images = append(images, libraryapp.Image{ID: id, UserID: userID})
		}
	}
	return images, nil
}

// callCount 返回已收到的调用次数，用于确认无附图时零查询。
func (f *fakeResaleInspectionLibraryImageReader) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// newTestResaleInspectionImageOwnership 构造注入了预设归属集合的归属判定适配器。
// owned 是该用户名下真实存在的图片主键；readErr 非 nil 时模拟读库故障。
func newTestResaleInspectionImageOwnership(t *testing.T, owned []int64, readErr error) (*ResaleInspectionImageOwnership, *fakeResaleInspectionLibraryImageReader) {
	t.Helper()
	// ownedSet 是把入参主键转成集合，便于按主键命中。
	ownedSet := make(map[int64]struct{}, len(owned))
	// id 是当前遍历的归属主键。
	for _, id := range owned {
		ownedSet[id] = struct{}{}
	}
	// reader 是记录调用的图片元数据读取替身。
	reader := &fakeResaleInspectionLibraryImageReader{owned: ownedSet, readErr: readErr}
	// ownership、err 保存构造结果与失败原因。
	ownership, err := NewResaleInspectionImageOwnership(reader)
	if err != nil {
		t.Fatalf("NewResaleInspectionImageOwnership: %v", err)
	}
	return ownership, reader
}

// TestResaleInspectionImageOwnershipRejectsNilPort 验证端口缺失时构造期即拒绝，而不是容忍到写入时才暴露。
func TestResaleInspectionImageOwnershipRejectsNilPort(t *testing.T) {
	// ownership、err 保存构造结果与失败原因。
	ownership, err := NewResaleInspectionImageOwnership(nil)
	if err == nil || ownership != nil {
		t.Fatalf("端口为 nil 必须构造失败: ownership=%+v err=%v", ownership, err)
	}
}

// TestResaleInspectionImageOwnershipSkipsEmptyIDs 验证空入参不产生任何图片库查询。
func TestResaleInspectionImageOwnershipSkipsEmptyIDs(t *testing.T) {
	// ownership、reader 是归属判定适配器与图片元数据读取替身。
	ownership, reader := newTestResaleInspectionImageOwnership(t, nil, nil)

	// err 保存归属判定的失败原因。
	if err := ownership.OwnsImages(context.Background(), 1, nil); err != nil {
		t.Fatalf("空入参必须判定为全部归属: %v", err)
	}
	if reader.callCount() != 0 {
		t.Fatalf("空入参不得产生任何查询: calls=%d", reader.callCount())
	}
}

// TestResaleInspectionImageOwnershipAcceptsOwnedIDs 验证全部主键归属该用户时返回 nil，且只查一次。
func TestResaleInspectionImageOwnershipAcceptsOwnedIDs(t *testing.T) {
	// ownership、reader 是认定 3 与 5 归属该用户的适配器与替身。
	ownership, reader := newTestResaleInspectionImageOwnership(t, []int64{3, 5}, nil)

	// err 保存归属判定的失败原因。
	if err := ownership.OwnsImages(context.Background(), 7, []int64{3, 5}); err != nil {
		t.Fatalf("全部归属时必须返回 nil: %v", err)
	}
	if reader.callCount() != 1 {
		t.Fatalf("单次判定最多一次查询: calls=%d", reader.callCount())
	}
	if len(reader.gotUserIDs) != 1 || reader.gotUserIDs[0] != 7 {
		t.Fatalf("必须按当前用户隔离查询: %+v", reader.gotUserIDs)
	}
}

// TestResaleInspectionImageOwnershipRejectsMissingID 验证任一主键不归属该用户时返回 ErrImageNotFound。
func TestResaleInspectionImageOwnershipRejectsMissingID(t *testing.T) {
	// ownership、_ 是只认定 3 归属该用户的适配器与替身。
	ownership, _ := newTestResaleInspectionImageOwnership(t, []int64{3}, nil)

	// err 保存归属判定的失败原因。
	err := ownership.OwnsImages(context.Background(), 1, []int64{3, 9})
	if !errors.Is(err, resaleapp.ErrImageNotFound) {
		t.Fatalf("缺失主键必须返回 ErrImageNotFound: %v", err)
	}
}

// TestResaleInspectionImageOwnershipRejectsMissingIDWithDuplicates 验证「有重复且有缺失」不会被长度比较误判成全部归属。
// 底层对重复主键返回重复行：入参 [3,3,9] 返回 2 行，长度相等但主键 9 并不归属该用户。
// 用长度比较的实现会在这里放过越权引用，因此本用例是判定口径的回归护栏。
func TestResaleInspectionImageOwnershipRejectsMissingIDWithDuplicates(t *testing.T) {
	// ownership、_ 是只认定 3 归属该用户的适配器与替身。
	ownership, _ := newTestResaleInspectionImageOwnership(t, []int64{3}, nil)

	// err 保存归属判定的失败原因。
	err := ownership.OwnsImages(context.Background(), 1, []int64{3, 3, 9})
	if !errors.Is(err, resaleapp.ErrImageNotFound) {
		t.Fatalf("重复主键掩盖的缺失必须仍返回 ErrImageNotFound: %v", err)
	}
}

// TestResaleInspectionImageOwnershipAcceptsDuplicateOwnedIDs 验证重复但全部归属的主键不会因差集判定被误拒。
func TestResaleInspectionImageOwnershipAcceptsDuplicateOwnedIDs(t *testing.T) {
	// ownership、_ 是认定 3 与 5 归属该用户的适配器与替身。
	ownership, _ := newTestResaleInspectionImageOwnership(t, []int64{3, 5}, nil)

	// err 保存归属判定的失败原因。
	if err := ownership.OwnsImages(context.Background(), 1, []int64{3, 3, 5}); err != nil {
		t.Fatalf("重复且全部归属时必须返回 nil: %v", err)
	}
}

// TestResaleInspectionImageOwnershipPropagatesReadFailure 验证底层读库故障原样上抛，不被伪装成「图片不存在」。
// 把故障映射成 404 会让使用者去核对一个并不存在的图片，掩盖真实故障。
func TestResaleInspectionImageOwnershipPropagatesReadFailure(t *testing.T) {
	// ownership、_ 是每次读取都失败的适配器与替身。
	ownership, _ := newTestResaleInspectionImageOwnership(t, []int64{3}, errInspectionOwnershipReadFailed)

	// err 保存归属判定的失败原因。
	err := ownership.OwnsImages(context.Background(), 1, []int64{3})
	if !errors.Is(err, errInspectionOwnershipReadFailed) {
		t.Fatalf("读库故障必须原样上抛: %v", err)
	}
	if errors.Is(err, resaleapp.ErrImageNotFound) {
		t.Fatalf("读库故障不得伪装成图片不存在: %v", err)
	}
}

// TestResaleInspectionImageOwnershipRejectsNilReceiver 验证 nil 接收者调用时返回明确错误而不是 panic。
func TestResaleInspectionImageOwnershipRejectsNilReceiver(t *testing.T) {
	// ownership 是未初始化的 nil 接收者。
	var ownership *ResaleInspectionImageOwnership

	// err 保存归属判定的失败原因。
	if err := ownership.OwnsImages(context.Background(), 1, []int64{3}); err == nil {
		t.Fatal("nil 接收者必须返回错误")
	}
}

// TestNewResaleInspectionImageOwnershipFactoryRejectsNilDependencies 验证依赖工厂在转卖依赖缺失时返回错误。
func TestNewResaleInspectionImageOwnershipFactoryRejectsNilDependencies(t *testing.T) {
	// deps 是未初始化的 nil 依赖工厂。
	var deps *ResaleDependencies

	// ownership、err 保存工厂返回结果与失败原因。
	ownership, err := deps.NewResaleInspectionImageOwnership(nil)
	if err == nil || ownership != nil {
		t.Fatalf("转卖依赖缺失必须返回错误: ownership=%+v err=%v", ownership, err)
	}
}
