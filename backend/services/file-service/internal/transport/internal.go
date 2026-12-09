package transport

import (
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	contracts "go-cloud-storage/backend/pkg/contracts"
	rpc "go-cloud-storage/backend/pkg/rpc"
	repository "go-cloud-storage/backend/services/file-service/internal/adapters/repository"
	domain "go-cloud-storage/backend/services/file-service/internal/domain"
)

func RegisterFileInternal(r *gin.Engine, token string, db *gorm.DB) {
	repo := repository.NewFileRepository(db)
	r.POST(rpc.Prefix+"files/:action", rpc.Protect(token), func(c *gin.Context) {
		var in contracts.FileRequest
		if !rpc.Bind(c, &in) {
			return
		}
		switch c.Param("action") {
		case "get":
			f, err := repo.GetUserFileByID(in.UserID, in.ID)
			if err != nil || f == nil || f.IsDeleted {
				c.Status(404)
				return
			}
			c.JSON(200, fileRecord(*f))
		case "batch":
			if len(in.IDs) > 1000 {
				c.Status(400)
				return
			}
			files, err := repo.GetFileByIds(in.IDs)
			if err != nil {
				c.Status(503)
				return
			}
			out := make([]contracts.FileMetadata, 0, len(files))
			for _, f := range files {
				if !f.IsDeleted {
					out = append(out, fileRecord(f))
				}
			}
			c.JSON(200, out)
		case "list-indexable":
			extensions := normalizeExtensions(in.Extensions)
			if in.UserID <= 0 || len(extensions) == 0 || len(extensions) > 20 || in.Offset < 0 || in.Limit < 0 || in.Limit > 200 {
				c.Status(400)
				return
			}
			files, err := repo.ListUserFilesByExtensions(c.Request.Context(), in.UserID, extensions, in.Offset, in.Limit)
			if err != nil {
				c.Status(503)
				return
			}
			out := make([]contracts.FileMetadata, 0, len(files))
			for _, f := range files {
				if !f.IsDeleted && !f.IsDir {
					out = append(out, fileRecord(f))
				}
			}
			c.JSON(200, out)
		case "subtree-ids":
			folderID := strings.TrimSpace(in.FolderID)
			if folderID == "" {
				folderID = strings.TrimSpace(in.ID)
			}
			extensions := normalizeExtensions(in.Extensions)
			if in.UserID <= 0 || folderID == "" || len(folderID) > 64 || len(extensions) > 20 || in.Limit < 0 || in.Limit > 5000 {
				c.Status(400)
				return
			}
			ids, err := repo.ListSubtreeFileIDs(c.Request.Context(), in.UserID, folderID, extensions, in.Limit)
			if err != nil {
				c.Status(503)
				return
			}
			if ids == nil {
				ids = []string{}
			}
			c.JSON(200, ids)
		default:
			c.Status(404)
		}
	})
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

func fileRecord(f domain.File) contracts.FileMetadata {
	return contracts.FileMetadata{ShareVersion: f.ShareVersion, Id: f.Id, UserId: f.UserId, Name: f.Name, Size: f.Size, SizeStr: f.SizeStr, IsDir: f.IsDir, FileExtension: f.FileExtension, FileURL: f.FileURL, ThumbnailURL: f.ThumbnailURL, OssObjectKey: f.OssObjectKey, FileHash: f.FileHash, ParentId: contracts.NullableString{String: f.ParentId.String, Valid: f.ParentId.Valid}, IsDeleted: f.IsDeleted, CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt}
}
