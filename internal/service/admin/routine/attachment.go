package routine

import (
	"context"
	"fmt"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/upload"
	"github.com/ai-go-hub/ai-go-admin/internal/model"
	repoCommon "github.com/ai-go-hub/ai-go-admin/internal/repository/common"
	"github.com/ai-go-hub/ai-go-admin/internal/service"
)

// AttachmentService 附件服务
type AttachmentService struct {
	service.IService[model.Attachment]
	repo *repoCommon.AttachmentRepository
}

// NewAttachmentService 创建附件服务实例
func NewAttachmentService(repo *repoCommon.AttachmentRepository) *AttachmentService {
	return &AttachmentService{
		IService: service.NewService(repo),
		repo:     repo,
	}
}

// Delete 覆写通用删除方法：删除记录前先通过驱动删除物理文件，但仅在没有其它附件记录仍指向同一物理文件时才删文件。
// 判定「无人再用」的条件：仍有其它附件记录指向同一物理文件（driver + url 相同，自定义文件名模板不含 {topic} 时可能出现）。
// 引用计数 quote 不作为保留依据：quote 只是同一 (topic, sha1) 重复上传（秒传命中）的累加计数，不会产生第二条附件记录；
// 若删附件记录不删文件只会留下无附件记录的孤儿文件；
//
// 记录本身始终删除，避免附件管理里“删了却还在”的困惑。
func (s *AttachmentService) Delete(ctx context.Context, opts service.Options) error {
	// 查询待删除的附件记录，获取 Driver / URL
	pkField, err := s.repo.PrimaryKeyField()
	if err != nil {
		return err
	}

	wheres := []service.WhereGroup{{
		Wheres: []service.Where{{
			Field:    pkField,
			Operator: "IN",
			Value:    opts.PrimaryKeyValues,
		}},
	}}

	// 显式传递 Limit，避免通用列表默认的 limit=10 截断，导致超出部分物理文件不会被处理
	attachments, err := s.IService.List(ctx, service.Options{
		Wheres: wheres,
		Limit:  len(opts.PrimaryKeyValues),
	})
	if err != nil {
		return err
	}

	// 本次将被删除的记录 ID，用于判断物理文件是否仍被其它记录共用
	excludeIDs := make([]uint, 0, len(attachments))
	for _, att := range attachments {
		excludeIDs = append(excludeIDs, att.ID)
	}

	// 遍历删除物理文件
	for _, att := range attachments {
		shared, err := s.repo.URLReferencedByOthers(ctx, att.Driver, att.URL, excludeIDs)
		if err != nil {
			return fmt.Errorf("检查附件引用失败: %w", err)
		}
		if shared {
			continue // 其它附件记录仍指向同一文件，保留
		}
		d, err := upload.NewDriver(att.Driver)
		if err != nil {
			return fmt.Errorf("驱动 %s 错误，文件删除失败: %w", att.Driver, err)
		}
		if err := d.Delete(att.URL); err != nil {
			return fmt.Errorf("删除文件失败: %s, 驱动: %s, err: %w", att.URL, att.Driver, err)
		}
	}

	// 删除数据库记录
	return s.IService.Delete(ctx, opts)
}
