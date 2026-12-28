package resale

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ErrKnowledgeResyncNoListedPurchase 表示该上架商品没有关联任何仍可能成交的采购单，重同步无法定位事实来源。
// 无效输入（用户主键非正、账号或商品标识为空白）也复用本哨兵：本用例不自行发明第二种授权错误，
// 账号归属已由上层校验，这里只需要拒绝无法定位事实来源的调用。
var ErrKnowledgeResyncNoListedPurchase = errors.New("该商品没有关联的已上架采购单")

// ListedPurchase 是重同步按上架商品反查采购单的应用层值对象；不含成本、底价或毛利任何数值。
// 该结构刻意比 Purchase 窄：反查端口只允许带回重同步真正需要的两项事实，
// 采购台账里的买入价、底价与目标毛利在类型上就无法越过端口边界进入知识库。
type ListedPurchase struct {
	// ID 是采购单主键，用于关联最新验货记录。
	ID int64
	// ConditionNote 是采购单成色备注原文，属于可对买家披露的白名单事实。
	ConditionNote string
}

// ListedPurchaseFinder 是重同步按上架商品反查采购单的窄端口；实现方必须带 user 过滤。
// 该端口由本包（消费者）定义并只服务于重同步，不扩展既有的 PurchaseRepository：
// 扩展会把「带 user 过滤的反查」这条授权口径扩散到全部既有实现与测试。
type ListedPurchaseFinder interface {
	// FindByListedItem 按用户、上架账号与平台商品标识返回仍可能成交的采购单候选，按主键倒序。
	FindByListedItem(ctx context.Context, userID int64, cookieID, itemID string) ([]ListedPurchase, error)
}

// ListedDraftFinder 是重同步按上架商品反查已上架草稿的窄端口。
// 只返回已上架草稿：草稿态与远端结果不确定态都不代表平台上架事实成立，据此写入知识库会把从未上架成功的邮费与发货地当成在售事实。
type ListedDraftFinder interface {
	// FindPublishedByItem 按用户、上架账号与平台商品标识返回已上架草稿；无匹配时返回 ErrDraftNotFound。
	FindPublishedByItem(ctx context.Context, userID int64, cookieID, itemID string) (Draft, error)
}

// KnowledgeResyncService 编排商品 AI 知识库的一键重同步：反查采购单与草稿、复核验货门禁、
// 按既有白名单组装事实并写入系统区。它与发布链路共用同一套事实来源与门禁口径，保证重同步幂等。
//
// 本服务不持有任何可变并发状态：四个端口与时钟在构造期一次性注入，之后只读，
// 因此单个实例可被多个请求并发调用而不需要额外加锁。
// 它只做本地数据库读写，绝不发起任何网络或平台请求，因此重同步不参与账号级节流。
type KnowledgeResyncService struct {
	// purchases 按上架商品反查仍可能成交的采购单候选；实现方必须带 user 过滤，这是本用例的授权依据。
	purchases ListedPurchaseFinder
	// drafts 按上架商品反查已上架草稿，邮费与发货地事实只能来自这里。
	drafts ListedDraftFinder
	// inspections 提供「最新验货结论必须为通过」的唯一门禁口径，与草稿生成和发布共用同一个方法。
	inspections *InspectionService
	// syncer 把白名单事实写入商品 AI 知识库系统区；本用例只写系统区，绝不触碰人工区与三态覆盖。
	syncer ItemKnowledgeSyncer
	// now 返回本次同步写入的 Unix 秒；由组合根注入，测试可替换为固定值以获得确定性时间。
	now clock
}

// NewKnowledgeResyncService 构造重同步服务并校验必需端口；任一必需端口为 nil 时返回错误。
// purchases 是带 user 过滤的采购单反查端口；drafts 是已上架草稿反查端口；
// inspections 提供验货门禁；syncer 是知识库系统区写入端口；
// now 返回当前 Unix 秒，nil 时回落系统时钟（秒级足够满足同步时间粒度）。
func NewKnowledgeResyncService(purchases ListedPurchaseFinder, drafts ListedDraftFinder, inspections *InspectionService, syncer ItemKnowledgeSyncer, now clock) (*KnowledgeResyncService, error) {
	if purchases == nil || drafts == nil || inspections == nil || syncer == nil {
		return nil, errors.New("知识库重同步服务依赖端口不能为空")
	}
	// resolvedNow 是本服务实际生效的时钟；调用方未注入时取系统时钟，避免构造期把缺注入变成运行期空指针。
	resolvedNow := now
	if resolvedNow == nil {
		resolvedNow = func() int64 { return time.Now().Unix() }
	}
	return &KnowledgeResyncService{purchases: purchases, drafts: drafts, inspections: inspections, syncer: syncer, now: resolvedNow}, nil
}

// ResyncItemFacts 重新同步指定上架商品的公开事实到知识库系统区，返回写入的系统区正文与同步时间（Unix 秒）。
//
// 授权口径：采购单反查必须带 user 过滤，因此 userID 不是该商品归属人时必然查不到候选，
// 重同步会以 ErrKnowledgeResyncNoListedPurchase 拒绝而不是越权写入。
//
// 事实口径与发布链路完全一致：验货门禁复用 requirePassedInspection，事实组装复用 buildItemKnowledgeFacts，
// 因此同一商品重同步多少次都写入同一份白名单文本，不会因为另写一套组装逻辑而出现两处口径分叉。
// 整个过程只读本地数据库并写一次系统区，不发起任何网络或平台请求。
func (s *KnowledgeResyncService) ResyncItemFacts(ctx context.Context, userID int64, cookieID, itemID string) (facts string, syncedAtUnix int64, err error) {
	// trimmedCookieID、trimmedItemID 是去除首尾空白后的上架账号与平台商品标识；空白不算有效定位条件。
	trimmedCookieID, trimmedItemID := strings.TrimSpace(cookieID), strings.TrimSpace(itemID)
	if userID <= 0 || trimmedCookieID == "" || trimmedItemID == "" {
		return "", 0, ErrKnowledgeResyncNoListedPurchase
	}
	// candidates、findErr 保存仍可能成交的采购单候选与反查失败原因；反查失败必须原样上抛，不能伪装成「没有关联采购单」。
	candidates, findErr := s.purchases.FindByListedItem(ctx, userID, trimmedCookieID, trimmedItemID)
	if findErr != nil {
		return "", 0, findErr
	}
	if len(candidates) == 0 {
		return "", 0, ErrKnowledgeResyncNoListedPurchase
	}
	// purchase 是主键最大的候选采购单；底价反查同样按主键倒序取第一条，这里显式取最大值而不是依赖候选顺序，
	// 保证任何实现方返回的候选次序都不会改变「取哪一笔」这条口径。
	purchase := candidates[0]
	// candidate 是遍历候选时的当前元素。
	for _, candidate := range candidates {
		if candidate.ID > purchase.ID {
			purchase = candidate
		}
	}
	// inspection、inspectionErr 保存最新一条验货记录与门禁失败原因；ErrInspectionNotFound 与 ErrInspectionNotPassed 必须原样返回，上层据此映射 409。
	inspection, inspectionErr := s.inspections.requirePassedInspection(ctx, userID, purchase.ID)
	if inspectionErr != nil {
		return "", 0, inspectionErr
	}
	// draft、draftErr 保存已上架草稿与反查失败原因；草稿不存在时 ErrDraftNotFound 原样返回。
	draft, draftErr := s.drafts.FindPublishedByItem(ctx, userID, trimmedCookieID, trimmedItemID)
	if draftErr != nil {
		return "", 0, draftErr
	}
	// purchaseForFacts 是仅供白名单组装读取的采购单投影：只填 buildItemKnowledgeFacts 实际读取的主键与成色，
	// 其余字段一律保持零值，从结构上保证成本、底价、毛利、买入价与目标毛利不可能进入知识库系统区。
	purchaseForFacts := Purchase{ID: purchase.ID, ConditionNote: purchase.ConditionNote}
	// facts 是按既有白名单组装的公开事实文本；组装口径与发布链路共用同一个函数，本处不新增任何字段。
	facts = buildItemKnowledgeFacts(draft, purchaseForFacts, inspection)
	// syncedAt 是本次写入知识库系统区的同步时间（Unix 秒），取自注入时钟以便测试可确定性断言。
	syncedAt := s.now()
	// syncErr 保存知识库系统区写入失败原因；写入失败必须原样上抛，调用方据此得知本次重同步未生效。
	syncErr := s.syncer.SyncItemFacts(ctx, trimmedCookieID, trimmedItemID, facts, syncedAt)
	if syncErr != nil {
		return "", 0, syncErr
	}
	return facts, syncedAt, nil
}
