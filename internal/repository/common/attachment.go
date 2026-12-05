package common

import (
	"context"
	"errors"
	"time"

	"github.com/ai-go-hub/ai-go-admin/internal/model"
	"github.com/ai-go-hub/ai-go-admin/internal/repository"

	"gorm.io/gorm"
)

// AttachmentRepository 附件仓储，嵌入通用仓储并扩展附件专属查询
type AttachmentRepository struct {
	*repository.Repository[model.Attachment]
}

// NewAttachmentRepository 创建附件仓储实例
func NewAttachmentRepository(opts ...repository.Option) *AttachmentRepository {
	return &AttachmentRepository{
		Repository: repository.NewRepository[model.Attachment](opts...),
	}
}

// FindByTopicSha1 按「主题分类 + SHA1」查询附件，未找到返回 nil
func (r *AttachmentRepository) FindByTopicSha1(ctx context.Context, topic string, sha1 string) (*model.Attachment, error) {
	att, err := gorm.G[model.Attachment](r.DB()).Where("topic = ? AND sha1 = ?", topic, sha1).First(ctx)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &att, nil
}

// IncrementQuote 附件引用计数 +1，并更新最后上传时间与上传者
func (r *AttachmentRepository) IncrementQuote(ctx context.Context, id uint, now time.Time, userID uint, userType string) error {
	updates := map[string]any{
		"quote":          gorm.Expr("quote + ?", 1),
		"last_upload_at": now,
		"user_id":        userID,
		"user_type":      userType,
	}
	_, err := gorm.G[map[string]any](r.DB()).
		Table(model.Attachment{}.TableName()).
		Where("id = ?", id).
		Updates(ctx, updates)
	return err
}

// URLReferencedByOthers 判断同一物理文件（driver + url）是否仍被 excludeIDs 之外的附件记录引用
func (r *AttachmentRepository) URLReferencedByOthers(ctx context.Context, driver string, url string, excludeIDs []uint) (bool, error) {
	q := gorm.G[model.Attachment](r.DB()).Where("driver = ? AND url = ?", driver, url)
	if len(excludeIDs) > 0 {
		q = q.Where("id NOT IN ?", excludeIDs)
	}
	n, err := q.Count(ctx, "id")
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Save 入库附件记录
func (r *AttachmentRepository) Save(ctx context.Context, att *model.Attachment) error {
	return gorm.G[model.Attachment](r.DB()).Create(ctx, att)
}
