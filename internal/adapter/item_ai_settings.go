package adapter

import (
	"context"
	"errors"

	itemapp "xianyu-go/internal/application/items"
	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// ItemAISettingsRepository 将商品级 AI 配置应用端口适配到数据库仓储。
type ItemAISettingsRepository struct {
	// store 提供非敏感归属查询和商品 AI 配置持久化能力。
	store *db.Store
}

// NewItemAISettingsRepository 从商品专用依赖创建配置适配器，避免组合层接触通用 Store。
func NewItemAISettingsRepository(dependencies *ItemDependencies) *ItemAISettingsRepository {
	if dependencies == nil {
		return &ItemAISettingsRepository{}
	}
	return &ItemAISettingsRepository{store: dependencies.store}
}

// AccountOwned 判断账号是否属于指定用户，查询过程不读取或解密 Cookie。
func (repository *ItemAISettingsRepository) AccountOwned(ctx context.Context, userID int64, cookieID string) (bool, error) {
	if repository == nil || repository.store == nil || repository.store.Cookies == nil {
		return false, errors.New("商品 AI 配置账号仓储未初始化")
	}
	return repository.store.Cookies.ExistsOwned(ctx, userID, cookieID)
}

// ItemExists 判断账号下当前未删除商品是否存在。
func (repository *ItemAISettingsRepository) ItemExists(ctx context.Context, cookieID, itemID string) (bool, error) {
	if repository == nil || repository.store == nil || repository.store.Items == nil {
		return false, errors.New("商品 AI 配置商品仓储未初始化")
	}
	// itemErr 保存当前商品详情存在性查询错误。
	_, itemErr := repository.store.Items.Get(ctx, cookieID, itemID)
	if errors.Is(itemErr, db.ErrNotFound) {
		return false, nil
	}
	if itemErr != nil {
		return false, itemErr
	}
	return true, nil
}

// Get 读取商品级 AI 配置并转换为应用模型；两区与同步时间一并返回，供保存用例判断能否物理删除。
func (repository *ItemAISettingsRepository) Get(ctx context.Context, cookieID, itemID string) (itemapp.ItemAISettings, error) {
	if repository == nil || repository.store == nil || repository.store.ItemAISettings == nil {
		return itemapp.ItemAISettings{}, errors.New("商品 AI 配置存储未初始化")
	}
	// row 和 readErr 保存数据库配置行及读取错误。
	row, readErr := repository.store.ItemAISettings.Get(ctx, cookieID, itemID)
	if readErr != nil {
		return itemapp.ItemAISettings{}, readErr
	}
	return itemapp.ItemAISettings{
		CookieID:            row.CookieID,
		ItemID:              row.ItemID,
		Override:            row.Override,
		Context:             row.Context,
		SyncedContext:       row.SyncedContext,
		ContextManualLocked: row.ContextManualLocked,
		SyncedAtUnix:        row.SyncedAtUnix,
	}, nil
}

// Upsert 将应用配置转换为数据库行并持久化；系统区与同步时间不参与本次写入，由数据库层固定重置。
func (repository *ItemAISettingsRepository) Upsert(ctx context.Context, settings itemapp.ItemAISettings) error {
	if repository == nil || repository.store == nil || repository.store.ItemAISettings == nil {
		return errors.New("商品 AI 配置存储未初始化")
	}
	return repository.store.ItemAISettings.Upsert(ctx, db.ItemAISettingsRow{
		CookieID:            settings.CookieID,
		ItemID:              settings.ItemID,
		Override:            settings.Override,
		Context:             settings.Context,
		ContextManualLocked: settings.ContextManualLocked,
	})
}

// UpsertSyncedFacts 只写系统区与同步时间，不触碰人工区与三态覆盖。
func (repository *ItemAISettingsRepository) UpsertSyncedFacts(ctx context.Context, cookieID, itemID, syncedContext string, syncedAtUnix int64) error {
	if repository == nil || repository.store == nil || repository.store.ItemAISettings == nil {
		return errors.New("商品 AI 配置存储未初始化")
	}
	return repository.store.ItemAISettings.UpsertSyncedFacts(ctx, cookieID, itemID, syncedContext, syncedAtUnix)
}

// Delete 删除商品独立配置并恢复默认继承语义。
func (repository *ItemAISettingsRepository) Delete(ctx context.Context, cookieID, itemID string) error {
	if repository == nil || repository.store == nil || repository.store.ItemAISettings == nil {
		return errors.New("商品 AI 配置存储未初始化")
	}
	return repository.store.ItemAISettings.Delete(ctx, cookieID, itemID)
}

var _ itemapp.ItemAISettingsRepository = (*ItemAISettingsRepository)(nil)

// ItemKnowledgeSyncer 把上架成功后的公开商品事实写入商品 AI 知识库系统区。
//
// 它是 resale 应用层的 ItemKnowledgeSyncer 端口实现：适配器只负责把请求原样落到商品 AI 配置仓储，
// 不做任何内容裁剪或补充。白名单过滤由应用层负责，适配器不得在此处新增任何字段，
// 否则「系统区只含可披露事实」这条约束就会在适配器一侧被绕过。
type ItemKnowledgeSyncer struct {
	// repository 是商品 AI 配置仓储；缺失时同步直接报错，不静默假装成功。
	repository *ItemAISettingsRepository
}

// NewItemKnowledgeSyncer 从商品 AI 配置仓储创建同步端口适配器。
func NewItemKnowledgeSyncer(repository *ItemAISettingsRepository) *ItemKnowledgeSyncer {
	return &ItemKnowledgeSyncer{repository: repository}
}

// SyncItemFacts 把上架事实写入指定商品的知识库系统区。
//
// ctx 是调用方上下文；cookieID、itemID 是上架账号与平台商品标识；
// facts 是已通过应用层白名单过滤的公开事实文本；syncedAtUnix 是同步时间（Unix 秒）。
// 返回值是写入错误；人工区与三态覆盖不受影响。
func (syncer *ItemKnowledgeSyncer) SyncItemFacts(ctx context.Context, cookieID, itemID, facts string, syncedAtUnix int64) error {
	if syncer == nil || syncer.repository == nil {
		return errors.New("商品知识库同步端口未初始化")
	}
	return syncer.repository.UpsertSyncedFacts(ctx, cookieID, itemID, facts, syncedAtUnix)
}

var _ resaleapp.ItemKnowledgeSyncer = (*ItemKnowledgeSyncer)(nil)
