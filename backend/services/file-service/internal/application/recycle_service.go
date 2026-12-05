package application

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repository "go-cloud-storage/backend/services/file-service/internal/adapters/repository"
	domain "go-cloud-storage/backend/services/file-service/internal/domain"
)

const defaultExpiredJobScanLimit = 200

type RecycleJobPublisher interface {
	PublishExpiredFilePurge(ctx context.Context, fileID string) error
}

// RestoreEventPublisher persists file restoration events in the same
// transaction as the restored metadata.
type RestoreEventPublisher interface {
	QueueRestored(tx *gorm.DB, files []domain.File) error
}

type RecycleService interface {
	GetRecycleFiles(userId int, page, pageSize int) ([]map[string]interface{}, int64, error)
	DeleteOne(ctx context.Context, userId int, fileId string) error
	DeleteSelected(ctx context.Context, userId int, fileIds []string) error
	ClearRecycles(ctx context.Context, userId int) error
	RestoreOne(userId int, fileId string) error
	RestoreSelected(userId int, fileIds []string) error
	DispatchExpiredPurgeJobs(ctx context.Context, limit int) (int, error)
	PurgeExpired(ctx context.Context, fileIDs []string) error
}

type recycleService struct {
	db            *gorm.DB
	recycleRepo   repository.RecycleRepository
	fileRepo      repository.FileRepository
	purge         RecyclePurgeService
	publisher     RecycleJobPublisher
	restoreEvents RestoreEventPublisher
}

func NewRecycleService(
	db *gorm.DB,
	recycleRepo repository.RecycleRepository,
	fileRepo repository.FileRepository,
	purge RecyclePurgeService,
	publisher RecycleJobPublisher,
	restoreEvents RestoreEventPublisher,
) RecycleService {
	return &recycleService{
		db:            db,
		recycleRepo:   recycleRepo,
		fileRepo:      fileRepo,
		purge:         purge,
		publisher:     publisher,
		restoreEvents: restoreEvents,
	}
}

// TrashItem 回收站项目响应结构
type TrashItem struct {
	FileId      string `json:"file_id"`
	Name        string `json:"name"`
	IsDir       bool   `json:"is_dir"`
	Size        int64  `json:"size"`
	DeletedDate string `json:"deleted_date"`
	ExpireTime  int    `json:"expire_time"`
}

// GetRecycleFiles 获取用户的回收站项目
func (s *recycleService) GetRecycleFiles(userId int, page, pageSize int) ([]map[string]interface{}, int64, error) {
	items, total, err := s.recycleRepo.GetFiles(userId, page, pageSize)
	if err != nil {
		return nil, 0, err
	}
	var res []map[string]interface{}

	// 准备返回数据
	for _, item := range items {
		res = append(res, map[string]interface{}{
			"fileId":      item.FileId,
			"name":        item.Name,
			"isDir":       item.IsDir,
			"size_str":    item.SizeStr,
			"deletedDate": item.DeletedAt.Format(time.RFC3339),
			"expireDays":  int(item.ExpireAt.Sub(item.DeletedAt).Hours() / 24),
		})
	}

	return res, total, nil
}

func (s *recycleService) DeleteOne(ctx context.Context, userId int, fileId string) error {
	if userId > 0 {
		if err := s.verifyOwnership(nil, userId, []string{fileId}); err != nil {
			return err
		}
	}
	return s.purge.PurgeOne(ctx, fileId)
}

func (s *recycleService) DeleteSelected(ctx context.Context, userId int, fileIds []string) error {
	// userId <= 0 表示系统级操作（如过期清理），跳过权限校验
	if userId > 0 {
		if err := s.verifyOwnership(nil, userId, fileIds); err != nil {
			return err
		}
	}
	return s.purge.PurgeFiles(ctx, fileIds)
}

func (s *recycleService) ClearRecycles(ctx context.Context, userId int) error {
	fileIDs, err := s.recycleRepo.GetAllFileIds(nil, userId)
	if err != nil {
		return err
	}
	return s.purge.PurgeFiles(ctx, fileIDs)
}
func (s *recycleService) RestoreOne(userId int, fileId string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		return s.restoreItems(tx, userId, []string{fileId})
	})
}
func (s *recycleService) RestoreSelected(userId int, fileIds []string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		return s.restoreItems(tx, userId, fileIds)
	})
}

// restoreItems 恢复回收站项目。文件夹会递归恢复整棵子树（子文件一并出回收站），
// 避免子文件滞留回收站中被 7 天过期清理而丢失。
func (s *recycleService) restoreItems(tx *gorm.DB, userId int, fileIds []string) error {
	var owner domain.StorageQuota
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&owner, userId).Error; err != nil {
		return err
	}
	if err := s.verifyOwnership(tx, userId, fileIds); err != nil {
		return err
	}

	var recycleIDs []string // 需要删除的回收站记录（含子项）
	var fileIDs []string    // 普通文件（非目录），需要单独标记未删除

	for _, fid := range fileIds {
		var f domain.File
		if err := tx.Where("id = ?", fid).First(&f).Error; err != nil {
			return err
		}
		if f.ParentId.Valid {
			var parent domain.File
			err := tx.Where("id = ? AND is_deleted = ?", f.ParentId.String, false).First(&parent).Error
			if err != nil && err != gorm.ErrRecordNotFound {
				return err
			}
			if err == gorm.ErrRecordNotFound {
				var root domain.File
				if err := tx.Where("user_id = ? AND name = ? AND is_dir = ? AND parent_id IS NULL AND is_deleted = ?", userId, "/", true, false).First(&root).Error; err != nil {
					return err
				}
				f.ParentId.String = root.Id
				if err := tx.Model(&f).Update("parent_id", root.Id).Error; err != nil {
					return err
				}
			}
		}
		var duplicates int64
		if err := tx.Model(&domain.File{}).Where("user_id = ? AND parent_id = ? AND name = ? AND is_deleted = ? AND id <> ?", userId, f.ParentId.String, f.Name, false, fid).Count(&duplicates).Error; err != nil {
			return err
		}
		if duplicates > 0 {
			return fmt.Errorf("恢复位置已存在同名文件：%s", f.Name)
		}
		if f.IsDir {
			ids, err := s.fileRepo.RestoreSubtree(tx, fid)
			if err != nil {
				return err
			}
			recycleIDs = append(recycleIDs, ids...)
		} else {
			fileIDs = append(fileIDs, fid)
			recycleIDs = append(recycleIDs, fid)
		}
	}

	if err := s.fileRepo.MarkAsNotDeleted(tx, fileIDs, nil); err != nil {
		return err
	}
	if s.restoreEvents != nil && len(recycleIDs) > 0 {
		var restored []domain.File
		if err := tx.Where("id IN ? AND is_dir = ? AND is_deleted = ?", recycleIDs, false, false).Find(&restored).Error; err != nil {
			return err
		}
		if err := s.restoreEvents.QueueRestored(tx, restored); err != nil {
			return err
		}
	}
	return s.recycleRepo.DeleteBatch(tx, recycleIDs)
}

func (s *recycleService) verifyOwnership(tx *gorm.DB, userId int, fileIds []string) error {
	count, err := s.recycleRepo.CountByUserAndFileIds(tx, userId, fileIds)
	if err != nil {
		return err
	}
	if int(count) != len(fileIds) {
		return fmt.Errorf("无权操作该文件")
	}
	return nil
}

// CleanExpiredItems 清理过期的回收站项目
func (s *recycleService) DispatchExpiredPurgeJobs(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = defaultExpiredJobScanLimit
	}
	fileIDs, err := s.recycleRepo.GetExpiredFileIds(limit)
	if err != nil {
		return 0, err
	}
	if len(fileIDs) == 0 {
		return 0, nil
	}

	if s.publisher == nil {
		if err := s.purge.PurgeExpired(ctx, fileIDs); err != nil {
			return 0, err
		}
		return len(fileIDs), nil
	}

	for _, fileID := range fileIDs {
		if err := s.publisher.PublishExpiredFilePurge(ctx, fileID); err != nil {
			return 0, err
		}
	}
	return len(fileIDs), nil
}

func (s *recycleService) PurgeExpired(ctx context.Context, fileIDs []string) error {
	return s.purge.PurgeExpired(ctx, fileIDs)
}
