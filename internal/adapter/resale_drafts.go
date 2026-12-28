package adapter

import (
	"context"

	resaleapp "xianyu-go/internal/application/resale"
)

// FindPublishedByItem 按用户、上架账号与平台商品标识反查已上架草稿，供知识库重同步取邮费与发货地事实。
// 只认 status='published'：草稿态与远端结果不确定态都不代表平台上架事实成立，
// 据此写入知识库会把从未上架成功的邮费与发货地当成在售商品的公开事实。
// 记录不存在或不属于该用户时返回应用层 ErrDraftNotFound；其余错误原样返回。
func (r *ResaleDraftRepository) FindPublishedByItem(ctx context.Context, userID int64, cookieID, itemID string) (resaleapp.Draft, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.Draft{}, err
	}
	// row、queryErr 保存数据库查询结果与失败原因。
	row, queryErr := r.store.ResaleDrafts.FindPublishedByItem(ctx, userID, cookieID, itemID)
	if queryErr != nil {
		return resaleapp.Draft{}, mapResaleDraftError(queryErr)
	}
	// draft、convertErr 保存转换结果与 JSON 列解码失败原因；发货地损坏必须报错，不能静默丢掉发货地事实。
	draft, convertErr := resaleDraftModel(*row)
	if convertErr != nil {
		return resaleapp.Draft{}, convertErr
	}
	return draft, nil
}

// 编译期确认适配器满足知识库重同步的已上架草稿反查端口。
var _ resaleapp.ListedDraftFinder = (*ResaleDraftRepository)(nil)
