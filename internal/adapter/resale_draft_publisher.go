package adapter

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	itemapp "xianyu-go/internal/application/items"
	libraryapp "xianyu-go/internal/application/library"
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleDraftPublishOperationPrefix 是草稿发布的操作标识前缀。
// 操作标识在 single_publish_operations 表里是全局主键而不是「用户 + 标识」复合主键，
// 因此必须把用户主键编进标识：否则不同用户各自发布的同号草稿会撞主键，
// 并在账本恢复路径上被判定为「读取不到自己的操作」而硬失败。
const resaleDraftPublishOperationPrefix = "resale-draft:"

// resaleDraftImageSource 是草稿发布所需的图片字节读取端口，由本适配器（消费者）定义并保持最小。
// 只声明发布真正用到的那一个方法：图片库的其它用例（上传、删除、引用检查）与发布无关，
// 让发布适配器依赖它们会把无关的失败面带进上架链路。
type resaleDraftImageSource interface {
	// ImageContent 返回图片元数据与字节；图片不存在或不属于该用户时返回应用层错误。
	// 字节只用于组装平台发布请求与计算指纹，禁止写入日志、错误信息或任何对外输出。
	ImageContent(ctx context.Context, userID, id int64) (libraryapp.Image, []byte, error)
}

// resaleDraftPublishService 是草稿发布所需的单品发布端口，由本适配器（消费者）定义并保持最小。
// 复用既有单品发布服务是为了让草稿发布走同一条操作账本路径：账本负责远端创建幂等与本地收口恢复，
// 本适配器不得另建第二条平台发布路径，也不得走批量发布（批量发布会自动追加确认发货动作，误建卡密自动化规则）。
type resaleDraftPublishService interface {
	// PublishSingle 执行一次带操作账本的单品发布；平台已创建但本地落库失败时通过 outcome.LocalSaveErr 表达。
	PublishSingle(ctx context.Context, input itemapp.PublishInput) (itemapp.PublishOutcome, error)
}

// ResaleDraftPublisher 把上架草稿适配为平台实物商品发布，落地 resaleapp.DraftPublisher 端口。
//
// 边界说明：
//  1. 发布走既有单品发布服务，因此远端创建幂等、状态检查点与本地收口恢复全部由操作账本负责。
//  2. 草稿发布的是实物商品，Virtual 显式写 false；漏写会退化成虚拟发布并误建卡密语义。
//  3. 本适配器只负责把草稿形状翻译成发布入参，不做任何价格算术、不判断验货结论、不改草稿状态。
type ResaleDraftPublisher struct {
	// images 按图片库主键读取实拍图字节。
	images resaleDraftImageSource
	// publisher 执行带操作账本的单品发布。
	publisher resaleDraftPublishService
}

// NewResaleDraftPublisher 构造草稿发布适配器。
// 任一端口为 nil 时立即返回错误：半构造的发布器一旦被使用，就会在上架链路上产生无法回滚的中间态。
func NewResaleDraftPublisher(images resaleDraftImageSource, publisher resaleDraftPublishService) (*ResaleDraftPublisher, error) {
	if images == nil || publisher == nil {
		return nil, errors.New("上架草稿发布依赖端口不能为空")
	}
	return &ResaleDraftPublisher{images: images, publisher: publisher}, nil
}

// resaleDraftOperationID 构造一次草稿发布的稳定操作标识。
// 同一草稿在网络重试或本地收口重放时必须得到同一个标识，账本才能把它识别为同一逻辑操作；
// 用户主键参与标识是为了避免跨用户主键冲突（见前缀常量说明）。
func resaleDraftOperationID(userID, draftID int64) string {
	return resaleDraftPublishOperationPrefix + strconv.FormatInt(userID, 10) + ":" + strconv.FormatInt(draftID, 10)
}

// loadResaleDraftImages 按图片库主键读取实拍图字节并转换为发布图片。
// 逐张读取而不是批量读取：图片库按主键单张读取才有归属校验，批量读取会忽略缺失主键，
// 让「引用了别人的图片」或「图片已被删除」在发布时才暴露成平台侧错误。
// input 是已通过应用层门禁校验的发布入参；返回值是按入参顺序排列的发布图片与读取失败原因。
func (p *ResaleDraftPublisher) loadResaleDraftImages(ctx context.Context, input resaleapp.DraftPublishInput) ([]itemapp.Image, error) {
	if len(input.ImageIDs) == 0 {
		return nil, errors.New("上架草稿没有实拍图，不能发布")
	}
	if len(input.ImageIDs) > libraryapp.MaxUploadFiles {
		return nil, fmt.Errorf("上架草稿实拍图不超过 %d 张", libraryapp.MaxUploadFiles)
	}
	// images 保存转换后的发布图片，容量按入参数量预留。
	images := make([]itemapp.Image, 0, len(input.ImageIDs))
	// imageID 是当前待读取的图片库主键。
	for _, imageID := range input.ImageIDs {
		// meta、data、readErr 保存该图片的元数据、字节与读取失败原因；
		// 任一张读不到都必须整体失败，不能只跳过这一张：少一张图会发布出与实拍证据不符的商品。
		meta, data, readErr := p.images.ImageContent(ctx, input.UserID, imageID)
		if readErr != nil {
			return nil, fmt.Errorf("读取上架实拍图失败: %w", readErr)
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("上架实拍图 %d 内容为空，不能发布", imageID)
		}
		images = append(images, itemapp.Image{Filename: meta.Filename, ContentType: meta.ContentType, Data: data})
	}
	return images, nil
}

// buildResaleDraftPublishInput 把草稿发布入参翻译成单品发布入参，并计算请求指纹。
// Virtual 显式写 false：草稿发布的必须是实物商品，实物与虚拟在平台侧的发货语义完全不同。
// 操作标识与指纹在此处一次性确定，后续重试必须复用同一组合，账本才能识别为同一逻辑操作。
// input 是已通过门禁校验的草稿发布入参；images 是已读取的实拍图；返回值是发布入参与指纹计算失败原因。
func buildResaleDraftPublishInput(input resaleapp.DraftPublishInput, images []itemapp.Image) (itemapp.PublishInput, error) {
	// location 是实物发布必需的发货地；应用层已校验八字段齐全，此处只做形状转换。
	location := &itemapp.Location{
		Area: input.Location.Area, City: input.Location.City, DivisionID: input.Location.DivisionID,
		Longitude: input.Location.Longitude, Latitude: input.Location.Latitude,
		POIID: input.Location.POIID, POIName: input.Location.POIName, Province: input.Location.Province,
	}
	// category 是人工指定的类目三字段；应用层已强制齐全，不交给平台自动推荐兜底。
	category := &itemapp.PublishCategory{
		CatID: input.CatID, CatName: input.CatName,
		ChannelCatID: input.ChannelCatID, TBCatID: input.TBCatID,
	}
	// publishInput 是翻译后的单品发布入参；转卖是单件无规格生意，因此规格与规格图保持为空。
	publishInput := itemapp.PublishInput{
		UserID: input.UserID, CookieID: input.CookieID,
		Title: input.Title, Description: input.Description,
		PriceCents: input.PriceCents, OriginalPriceCents: input.OriginalPriceCents,
		Quantity: input.Quantity, PostageMode: input.PostageMode, PostageCents: input.PostageCents,
		Virtual:  false,
		Location: location, Category: category, Images: images,
		OperationID: resaleDraftOperationID(input.UserID, input.DraftID),
	}
	// fingerprint、fingerprintErr 保存请求指纹与计算失败原因。
	fingerprint, fingerprintErr := itemapp.FingerprintPublishRequest(publishInput)
	if fingerprintErr != nil {
		return itemapp.PublishInput{}, fmt.Errorf("计算上架发布指纹失败: %w", fingerprintErr)
	}
	publishInput.RequestFingerprint = fingerprint
	return publishInput, nil
}

// PublishDraft 发布一件已通过门禁的实物商品，并映射发布结果到应用层语义。
//
// 结果映射口径：
//   - 远端结果不确定（账本隔离或平台响应缺少商品标识）时返回包装 ErrDraftPublishUncertain 的错误，
//     调用方据此把草稿标记为不确定并永久禁止自动重放。
//   - 平台已创建但本地商品落库失败时返回「可安全重试」错误：此时账本停在远端已确认状态，
//     重试同一操作标识只会重跑本地写入，不会重复创建远端商品。
//   - 平台响应 Cookie 未能持久化不算发布失败：商品确实已在平台创建且本地已落库，
//     把已成功的上架降级成失败会让使用者误以为没有上架；凭证问题由账号侧恢复链路处理。
func (p *ResaleDraftPublisher) PublishDraft(ctx context.Context, input resaleapp.DraftPublishInput) (resaleapp.DraftPublishResult, error) {
	if p == nil || p.images == nil || p.publisher == nil {
		return resaleapp.DraftPublishResult{}, errors.New("上架草稿发布适配器未初始化")
	}
	if strings.TrimSpace(input.CookieID) == "" {
		return resaleapp.DraftPublishResult{}, errors.New("上架草稿发布缺少账号标识")
	}
	// images、imagesErr 保存读取到的实拍图与读取失败原因。
	images, imagesErr := p.loadResaleDraftImages(ctx, input)
	if imagesErr != nil {
		return resaleapp.DraftPublishResult{}, imagesErr
	}
	// publishInput、buildErr 保存翻译后的发布入参与指纹计算失败原因。
	publishInput, buildErr := buildResaleDraftPublishInput(input, images)
	if buildErr != nil {
		return resaleapp.DraftPublishResult{}, buildErr
	}
	// outcome、publishErr 保存发布结果与调用错误。
	outcome, publishErr := p.publisher.PublishSingle(ctx, publishInput)
	if publishErr != nil {
		return resaleapp.DraftPublishResult{}, mapResaleDraftPublishError(publishErr)
	}
	// result 保存平台确认的商品结果。
	result := outcome.Result
	if result == nil || strings.TrimSpace(result.ItemID) == "" {
		// 走到这里说明发布端口返回成功但没有商品标识，与账本隔离一样属于结果不确定，必须禁止自动重放。
		return resaleapp.DraftPublishResult{}, fmt.Errorf("%w: 平台未返回商品标识", resaleapp.ErrDraftPublishUncertain)
	}
	if outcome.LocalSaveErr != nil {
		return resaleapp.DraftPublishResult{}, fmt.Errorf("上架已成功但本地商品落库失败，可安全重试: %w", outcome.LocalSaveErr)
	}
	return resaleapp.DraftPublishResult{ItemID: result.ItemID, ItemURL: result.ItemURL}, nil
}

// mapResaleDraftPublishError 把单品发布的不确定错误映射为草稿发布的不确定错误。
// 只有「远端可能已执行」这一类才映射：调用方据此永久禁止自动重放。
// 其余错误（包括同一操作标识被不同内容复用）原样返回，由调用方按普通失败处理。
func mapResaleDraftPublishError(err error) error {
	if errors.Is(err, itemapp.ErrPublishOperationUncertain) || errors.Is(err, itemapp.ErrPublishResultMissingItemID) {
		return fmt.Errorf("%w: %v", resaleapp.ErrDraftPublishUncertain, err)
	}
	return err
}

// 编译期确认适配器满足应用层端口。
var _ resaleapp.DraftPublisher = (*ResaleDraftPublisher)(nil)
