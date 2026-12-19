package common

import (
	"context"
	"time"

	"github.com/ai-go-hub/ai-go-admin/internal/model"
	"github.com/ai-go-hub/ai-go-admin/internal/repository"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CaptchaRepository 验证码仓储
type CaptchaRepository struct {
	*repository.Repository[model.Captcha]
}

// NewCaptchaRepository 创建验证码仓储实例
func NewCaptchaRepository(opts ...repository.Option) *CaptchaRepository {
	return &CaptchaRepository{
		Repository: repository.NewRepository[model.Captcha](opts...),
	}
}

// GetByKey 根据 key 查询验证码记录
func (r *CaptchaRepository) GetByKey(ctx context.Context, key string) (*model.Captcha, error) {
	record, err := gorm.G[model.Captcha](r.DB()).Where("key = ?", key).First(ctx)
	if err != nil {
		return nil, err
	}
	return &record, nil
}

// DeleteByKey 根据 key 删除验证码记录
func (r *CaptchaRepository) DeleteByKey(ctx context.Context, key string) error {
	_, err := gorm.G[model.Captcha](r.DB()).Where("key = ?", key).Delete(ctx)
	return err
}

// DeleteByKeyCounted 根据 key 删除验证码记录，返回实际删除的行数
func (r *CaptchaRepository) DeleteByKeyCounted(ctx context.Context, key, captchaType string) (int, error) {
	return gorm.G[model.Captcha](r.DB()).
		Where("key = ?", key).
		Where("type = ?", captchaType).
		Where("expired_at > ?", time.Now()).
		Delete(ctx)
}

// Save 保存验证码记录
func (r *CaptchaRepository) Save(ctx context.Context, record *model.Captcha) error {
	return gorm.G[model.Captcha](r.DB()).Create(ctx, record)
}

// SaveOrReplace 保存验证码记录，key 已存在时覆盖整行
// 逻辑验证码的 key 由业务标识派生，同一标识重复获取时需要覆盖上一条记录
func (r *CaptchaRepository) SaveOrReplace(ctx context.Context, record *model.Captcha) error {
	return gorm.G[model.Captcha](r.DB(), clause.OnConflict{UpdateAll: true}).Create(ctx, record)
}

// DeleteByKeyAndCode 按 key 与密文精确删除，密文不一致时不会误删
func (r *CaptchaRepository) DeleteByKeyAndCode(ctx context.Context, key, code string) error {
	_, err := gorm.G[model.Captcha](r.DB()).
		Where("key = ?", key).
		Where("code = ?", code).
		Delete(ctx)
	return err
}

// UpdateInfoByCode 按 key 与密文精确更新 info 列，返回实际更新行数
// 逻辑验证码用它累计错误次数：密文不一致说明记录已被并发重建，此时不应覆盖
func (r *CaptchaRepository) UpdateInfoByCode(ctx context.Context, key, code, info string) (int, error) {
	return gorm.G[model.Captcha](r.DB()).
		Where("key = ?", key).
		Where("code = ?", code).
		Update(ctx, "info", info)
}

// DeleteExpired 删除已过期的验证码记录
func (r *CaptchaRepository) DeleteExpired(ctx context.Context) error {
	_, err := gorm.G[model.Captcha](r.DB()).Where("expired_at < ?", time.Now()).Delete(ctx)
	return err
}
