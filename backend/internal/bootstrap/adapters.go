package bootstrap

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	contracts "go-cloud-storage/backend/pkg/contracts"
	eventing "go-cloud-storage/backend/pkg/platform/eventing"
	ports "go-cloud-storage/backend/pkg/ports"
	accountApp "go-cloud-storage/backend/internal/modules/account/application"
	aiPorts "go-cloud-storage/backend/internal/modules/ai/ports"
	fileRepoPkg "go-cloud-storage/backend/internal/modules/file/adapters/repository"
	fileDomain "go-cloud-storage/backend/internal/modules/file/domain"
	shareRepoPkg "go-cloud-storage/backend/internal/modules/share/adapters/repository"
)

func fileMetadata(f fileDomain.File) contracts.FileMetadata {
	return contracts.FileMetadata{
		ShareVersion:  f.ShareVersion,
		Id:            f.Id,
		UserId:        f.UserId,
		Name:          f.Name,
		Size:          f.Size,
		SizeStr:       f.SizeStr,
		IsDir:         f.IsDir,
		FileExtension: f.FileExtension,
		FileURL:       f.FileURL,
		ThumbnailURL:  f.ThumbnailURL,
		OssObjectKey:  f.OssObjectKey,
		FileHash:      f.FileHash,
		ParentId:      contracts.NullableString{String: f.ParentId.String, Valid: f.ParentId.Valid},
		IsDeleted:     f.IsDeleted,
		CreatedAt:     f.CreatedAt,
		UpdatedAt:     f.UpdatedAt,
	}
}

// provisionUserStorage initializes the user's storage quota and root folder inside
// the registration transaction, eliminating the per-request EnsureOwner write transaction.
func provisionUserStorage(quotaGB int) accountApp.AccountProvisioner {
	if quotaGB <= 0 {
		quotaGB = 10
	}
	return func(tx *gorm.DB, userID int, rootFolderID string) error {
		if userID <= 0 || rootFolderID == "" {
			return errors.New("invalid owner provisioning parameters")
		}
		now := time.Now()
		q := fileDomain.StorageQuota{
			UserID:    userID,
			Total:     int64(quotaGB) * 1024 * 1024 * 1024,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&q).Error; err != nil {
			return err
		}
		root := fileDomain.File{
			Id:        rootFolderID,
			UserId:    userID,
			Name:      "/",
			IsDir:     true,
			ParentId:  sql.NullString{},
			CreatedAt: now,
			UpdatedAt: now,
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&root).Error
	}
}

// directShareIndex bridges file lifecycle deletion to share invalidation in the
// same local ACID transaction, while still emitting file.deleted.v1 via Outbox
// for asynchronous AI vector cleanup.
type directShareIndex struct {
	shares     shareRepoPkg.ShareRepository
	emitEvents bool
}

func (s *directShareIndex) CountSharedFiles(userID int) (int64, error) {
	return s.shares.CountSharedFiles(userID)
}

func (s *directShareIndex) DeleteBatch(tx *gorm.DB, ids []string) error {
	if tx == nil {
		return errors.New("share invalidation requires file transaction")
	}
	if len(ids) == 0 {
		return nil
	}
	if err := s.shares.DeleteBatch(tx, ids); err != nil {
		return err
	}
	if !s.emitEvents {
		return nil
	}
	var files []fileDomain.File
	if err := tx.Where("id IN ?", ids).Find(&files).Error; err != nil {
		return err
	}
	versions := make(map[string]int64, len(files))
	for _, file := range files {
		versions[file.Id] = file.ShareVersion
	}
	if len(versions) == 0 {
		return nil
	}
	return eventing.Enqueue(tx, ports.Event{Type: "file.deleted.v1", Data: versions})
}

// directShareFileReader exposes file metadata to the share module in-process
// without cross-module repository imports or HTTP RPC hops.
type directShareFileReader struct {
	files fileRepoPkg.FileRepository
}

func (r *directShareFileReader) GetUserFileByID(userID int, id string) (*contracts.FileMetadata, error) {
	f, err := r.files.GetUserFileByID(userID, id)
	if err != nil || f == nil || f.IsDeleted {
		if err == nil {
			err = gorm.ErrRecordNotFound
		}
		return nil, err
	}
	record := fileMetadata(*f)
	return &record, nil
}

func (r *directShareFileReader) GetFileByIds(ids []string) ([]contracts.FileMetadata, error) {
	if len(ids) == 0 {
		return []contracts.FileMetadata{}, nil
	}
	files, err := r.files.GetFileByIds(ids)
	if err != nil {
		return nil, err
	}
	out := make([]contracts.FileMetadata, 0, len(files))
	for _, f := range files {
		if !f.IsDeleted {
			out = append(out, fileMetadata(f))
		}
	}
	return out, nil
}

func (r *directShareFileReader) ListFolderChildren(ctx context.Context, userID int, folderID string, page, pageSize int) ([]contracts.FileMetadata, int64, error) {
	if r == nil || r.files == nil || userID <= 0 || strings.TrimSpace(folderID) == "" {
		return []contracts.FileMetadata{}, 0, nil
	}
	files, total, err := r.files.GetFiles(ctx, userID, folderID, page, pageSize, "name", "asc")
	if err != nil {
		return nil, 0, err
	}
	out := make([]contracts.FileMetadata, 0, len(files))
	for _, f := range files {
		if !f.IsDeleted {
			out = append(out, fileMetadata(f))
		}
	}
	return out, total, nil
}

func (r *directShareFileReader) IsWithinFolder(ctx context.Context, userID int, rootFolderID, targetID string) (bool, error) {
	if r == nil || r.files == nil || userID <= 0 || strings.TrimSpace(rootFolderID) == "" || strings.TrimSpace(targetID) == "" {
		return false, nil
	}
	return r.files.IsSubFolder(ctx, userID, rootFolderID, targetID)
}

// directAIFileReader exposes file metadata and subtree queries directly to the
// AI module in-process, replacing the legacy internal HTTP RPC client.
type directAIFileReader struct {
	files fileRepoPkg.FileRepository
}

func (r *directAIFileReader) Get(_ context.Context, userID int, fileID string) (*contracts.FileMetadata, error) {
	if r == nil || r.files == nil || userID <= 0 || strings.TrimSpace(fileID) == "" {
		return nil, aiPorts.ErrFileNotFound
	}
	f, err := r.files.GetUserFileByID(userID, fileID)
	if err != nil || f == nil || f.IsDeleted {
		if errors.Is(err, gorm.ErrRecordNotFound) || f == nil || f.IsDeleted {
			return nil, aiPorts.ErrFileNotFound
		}
		return nil, err
	}
	record := fileMetadata(*f)
	return &record, nil
}

func (r *directAIFileReader) ListByExtensions(ctx context.Context, userID int, extensions []string, offset, limit int) ([]contracts.FileMetadata, error) {
	exts := normalizeExtensions(extensions)
	if userID <= 0 || len(exts) == 0 || r == nil || r.files == nil {
		return []contracts.FileMetadata{}, nil
	}
	files, err := r.files.ListUserFilesByExtensions(ctx, userID, exts, offset, limit)
	if err != nil {
		return nil, err
	}
	out := make([]contracts.FileMetadata, 0, len(files))
	for _, f := range files {
		if !f.IsDeleted && !f.IsDir {
			out = append(out, fileMetadata(f))
		}
	}
	return out, nil
}

func (r *directAIFileReader) ListSubtreeFileIDs(ctx context.Context, userID int, folderID string, extensions []string, limit int) ([]string, error) {
	folderID = strings.TrimSpace(folderID)
	if userID <= 0 || folderID == "" || r == nil || r.files == nil {
		return []string{}, nil
	}
	ids, err := r.files.ListSubtreeFileIDs(ctx, userID, folderID, normalizeExtensions(extensions), limit)
	if err != nil {
		return nil, err
	}
	if ids == nil {
		return []string{}, nil
	}
	return ids, nil
}

func normalizeExtensions(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(value), "."))
		if ext == "" {
			continue
		}
		if _, exists := seen[ext]; exists {
			continue
		}
		seen[ext] = struct{}{}
		out = append(out, ext)
	}
	return out
}
