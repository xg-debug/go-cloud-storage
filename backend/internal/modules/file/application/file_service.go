package application

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-cloud-storage/backend/pkg/filetypes"
	ports "go-cloud-storage/backend/pkg/ports"
	"go-cloud-storage/backend/pkg/utils"
	repository "go-cloud-storage/backend/internal/modules/file/adapters/repository"
	domain "go-cloud-storage/backend/internal/modules/file/domain"
)

const (
	// 对外返回的预签名 URL 有效期：文件 30 分钟、缩略图 24 小时。
	// 每次列表/详情请求都会重新签名，因此无需担心长期失效。
	presignedFileURLTTL  = 30 * time.Minute
	presignedThumbURLTTL = 24 * time.Hour
)

type FileItem struct {
	Id           string `json:"id"`
	Name         string `json:"name"`
	ParentId     string `json:"parent_id"`
	IsDir        bool   `json:"is_dir"`
	Size         int64  `json:"size"`
	SizeStr      string `json:"size_str"`
	Extension    string `json:"extension"`
	CreatedAt    string `json:"created_at"`
	Modified     string `json:"modified"`
	FileURL      string `json:"file_url"`
	ThumbnailURL string `json:"thumbnail_url"`
	FileCount    int64  `json:"file_count"`
}

type RecentFile struct {
	Date  string      `json:"date"`  // 例如 "2025-08-01"
	Range string      `json:"range"` // today / week / month
	Files []FileBrief `json:"files"`
}

type FileBrief struct {
	Id           string `json:"id"`
	Name         string `json:"name"`
	ParentId     string `json:"parent_id"`
	IsDir        bool   `json:"is_dir"`
	Size         int64  `json:"size"`
	SizeStr      string `json:"size_str"`
	Extension    string `json:"extension"`
	FileURL      string `json:"file_url"`
	ThumbnailURL string `json:"thumbnail_url"`
	CreatedAt    string `json:"created_at"`
	Modified     string `json:"modified"`
}

type FilePreview struct {
	ProxyPath        string `json:"proxy_path,omitempty"`
	Id               string `json:"id"`
	Name             string `json:"name"`
	Size             int64  `json:"size"`
	SizeStr          string `json:"size_str"`
	Extension        string `json:"extension"`
	FileURL          string `json:"file_url"`
	ThumbnailURL     string `json:"thumbnail_url"`
	CanPreview       bool   `json:"can_preview"`
	PreviewType      string `json:"preview_type"` // image, video, audio, text, pdf, office, other
	OfficePreviewURL string `json:"office_preview_url,omitempty"`
	Modified         string `json:"modified"`
	FilePath         string `json:"file_path"`
}

type DuplicateGroup struct {
	FileHash    string     `json:"fileHash"`
	FileSize    int64      `json:"fileSize"`
	SizeStr     string     `json:"sizeStr"`
	Count       int        `json:"count"`
	WastedSpace int64      `json:"wastedSpace"`
	WastedStr   string     `json:"wastedStr"`
	Files       []FileItem `json:"files"`
}

type FolderNode struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	ParentID string        `json:"parentId"`
	Children []*FolderNode `json:"children"`
}

type FileService interface {
	GetFileById(fileId string) (*domain.File, error)
	GetFiles(ctx context.Context, userId int, parentId string, page, pageSize int, sortBy, sortOrder string) ([]FileItem, int64, error)
	CreateFolder(userId int, folderName string, parentId string) (*domain.File, error)
	Rename(userId int, fileId, newName string) error
	Delete(fileId string, userId int) error
	CreateFileInfo(file *domain.File) error
	GetRecentFiles(userId int, timeRange string) ([]*RecentFile, error)
	GetFilePath(file *domain.File) (string, error)
	PreviewFile(userId int, fileId string) (*FilePreview, error)
	PreviewStream(ctx context.Context, userId int, fileId string) (io.ReadCloser, *domain.File, error)
	SearchFiles(userId int, keyword, parentId string, page, pageSize int) ([]FileItem, int64, error)

	GetFolderTree(ctx context.Context, userId int) ([]FolderNode, error)
	MoveFile(ctx context.Context, userId int, fileId, targetFolderId string) error
	CopyFile(ctx context.Context, userId int, fileId, targetFolderId string) error
	BatchDelete(userId int, fileIds []string) (*BatchOpResult, error)
	BatchMove(ctx context.Context, userId int, fileIds []string, targetFolderId string) (*BatchOpResult, error)
	EnsureFolderPath(ctx context.Context, userId int, parentId string, relativePath string) (string, int, error)

	ResolveFileURLs(ctx context.Context, file *domain.File) (string, string)
	ResolveThumbnailURL(ctx context.Context, file *domain.File) string

	Download(ctx context.Context, userId int, fileId string) (io.ReadCloser, *domain.File, error)
	DownloadRange(ctx context.Context, userId int, fileId string, start, end int64) (io.ReadCloser, *domain.File, int64, error)
	GetObjectSize(ctx context.Context, userId int, fileId string) (int64, error)
	GetPresignedDownloadURL(ctx context.Context, userId int, fileId string) (string, *domain.File, error)
	GetDownloadInfo(ctx context.Context, userId int, fileId string) (map[string]interface{}, error)
	DownloadBatchZip(ctx context.Context, userId int, fileIds []string) (io.ReadCloser, string, error)
	CreateBatchDownload(ctx context.Context, userId int, fileIds []string) (*BatchDownloadResult, error)
	GetDuplicateFiles(ctx context.Context, userId int) ([]DuplicateGroup, int64, error)
}

type fileService struct {
	db               *gorm.DB
	redis            *redis.Client
	fileRepo         repository.FileRepository
	storageQuotaRepo repository.StorageQuotaRepository
	shareRepo        ShareIndex
	minio            ports.Storage
}

func NewFileService(db *gorm.DB, redis *redis.Client, repo repository.FileRepository, storageQuotaRepo repository.StorageQuotaRepository, shareRepo ShareIndex, minio ports.Storage) FileService {
	return &fileService{db: db, redis: redis, fileRepo: repo, storageQuotaRepo: storageQuotaRepo, shareRepo: shareRepo, minio: minio}
}

func (s *fileService) GetFileById(fileId string) (*domain.File, error) {
	return s.fileRepo.GetFileById(fileId)
}

func (s *fileService) GetFiles(ctx context.Context, userId int, parentId string, page, pageSize int, sortBy, sortOrder string) ([]FileItem, int64, error) {
	files, total, err := s.fileRepo.GetFiles(ctx, userId, parentId, page, pageSize, sortBy, sortOrder)
	if err != nil {
		return nil, 0, err
	}

	// 一次性批量统计文件夹内文件数，避免 N+1 查询
	folderCounts := map[string]int64{}
	var folderIds []string
	for i := range files {
		if files[i].IsDir {
			folderIds = append(folderIds, files[i].Id)
		}
	}
	if len(folderIds) > 0 {
		if counts, cntErr := s.fileRepo.CountFilesInFolders(ctx, userId, folderIds); cntErr == nil {
			folderCounts = counts
		} else {
			slog.Warn("CountFilesInFolders failed", "error", cntErr)
		}
	}

	var fileList []FileItem
	for _, file := range files {
		parentId := ""
		if file.ParentId.Valid {
			parentId = file.ParentId.String
		}
		thumbURL := s.ResolveThumbnailURL(ctx, &file)
		fileList = append(fileList, FileItem{
			Id:           file.Id,
			Name:         file.Name,
			ParentId:     parentId,
			IsDir:        file.IsDir,
			Size:         file.Size,
			SizeStr:      file.SizeStr,
			Extension:    file.FileExtension,
			CreatedAt:    file.CreatedAt.Format(time.RFC3339),
			Modified:     file.UpdatedAt.Format(time.RFC3339),
			FileURL:      "",
			ThumbnailURL: thumbURL,
			FileCount:    folderCounts[file.Id],
		})
	}
	return fileList, total, nil
}

// ResolveThumbnailURL returns a short-lived presigned thumbnail URL only when a
// distinct thumbnail object exists. Full object URLs are signed on demand during
// preview/download to avoid unnecessary signing storms on list endpoints.
func (s *fileService) ResolveThumbnailURL(ctx context.Context, file *domain.File) string {
	if file == nil || file.IsDir || file.OssObjectKey == "" || s.minio == nil {
		return ""
	}
	if file.ThumbnailURL != "" && file.ThumbnailURL != file.FileURL {
		return s.minio.PresignStoredObjectURL(ctx, file.ThumbnailURL, presignedThumbURLTTL)
	}
	return ""
}

// ResolveFileURLs 为文件生成短期有效的预签名访问 URL（私有桶下对外一律不返回永久直链）。
// 文件夹或未上传对象返回空串。
func (s *fileService) ResolveFileURLs(ctx context.Context, file *domain.File) (string, string) {
	if file == nil || file.IsDir || file.OssObjectKey == "" || s.minio == nil {
		return "", ""
	}
	fileURL, _ := s.minio.PresignedGetPreviewURL(ctx, file.OssObjectKey, presignedFileURLTTL)
	var thumbURL string
	if file.ThumbnailURL != "" && file.ThumbnailURL != file.FileURL {
		thumbURL = s.minio.PresignStoredObjectURL(ctx, file.ThumbnailURL, presignedThumbURLTTL)
	}
	return fileURL, thumbURL
}

func (s *fileService) CreateFolder(userId int, folderName string, parentId string) (*domain.File, error) {
	ctx := context.Background()
	folderName = strings.TrimSpace(folderName)
	if err := validateFileName(folderName); err != nil {
		return nil, err
	}
	if err := s.ensureTargetFolder(ctx, userId, parentId); err != nil {
		return nil, err
	}
	exists, err := s.fileRepo.CheckDuplicateName(userId, parentId, folderName)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, errors.New("该目录下已有同名的文件夹")
	}
	folder, err := s.fileRepo.CreateFolder(userId, folderName, parentId)
	if err != nil {
		return nil, err
	}
	return folder, nil
}

func (s *fileService) Rename(userId int, fileId, newName string) error {
	newName = strings.TrimSpace(newName)
	if err := validateFileName(newName); err != nil {
		return err
	}
	file, err := s.fileRepo.GetUserFileByID(userId, fileId)
	if err != nil {
		return errors.New("文件不存在或无权限")
	}
	if isProtectedRootFolder(file) {
		return errors.New("不能重命名根目录")
	}
	if file.Name == newName {
		return nil
	}
	// 重名检查
	parentId := nullToString(file.ParentId)
	exists, err := s.fileRepo.CheckDuplicateName(userId, parentId, newName)
	if err != nil {
		return err
	}
	typeStr := "文件夹"
	if file.IsDir == false {
		typeStr = "文件"
	}
	if exists {
		return errors.New("该目录下已有同名的" + typeStr)
	}
	return s.fileRepo.RenameFile(userId, fileId, newName)
}

func (s *fileService) Delete(fileId string, userId int) error {
	file, err := s.fileRepo.GetFileById(fileId)
	if err != nil {
		return err
	}
	if file.UserId != userId {
		return errors.New("无权限操作该文件")
	}
	if file.IsDeleted {
		return errors.New("文件已删除")
	}
	if isProtectedRootFolder(file) {
		return errors.New("不能删除根目录")
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		var owner domain.StorageQuota
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&owner, userId).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ? AND user_id = ? AND is_deleted = ?", fileId, userId, false).First(&file).Error; err != nil {
			return err
		}
		if file.IsDir {
			deletedIds, err := s.fileRepo.SoftDeleteFolder(tx, userId, fileId)
			if err != nil {
				return err
			}

			// 删除即撤销分享：文件进回收站后其分享链接立即失效，
			// 防止回收站恢复后旧分享（含旧提取码）自动复活。
			if s.shareRepo != nil {
				if err := s.shareRepo.DeleteBatch(tx, deletedIds); err != nil {
					return err
				}
			}

			for _, id := range deletedIds {
				if err := s.fileRepo.AddToRecycle(tx, &domain.RecycleBin{
					FileId:    id,
					UserId:    userId,
					DeletedAt: time.Now(),
					ExpireAt:  time.Now().Add(7 * 24 * time.Hour),
				}); err != nil {
					return err
				}
			}
		} else {
			if err := s.fileRepo.SoftDeleteFile(tx, userId, fileId); err != nil {
				return err
			}

			// 删除即撤销分享（同上）
			if s.shareRepo != nil {
				if err := s.shareRepo.DeleteBatch(tx, []string{fileId}); err != nil {
					return err
				}
			}

			if err := s.fileRepo.AddToRecycle(tx, &domain.RecycleBin{
				FileId:    fileId,
				UserId:    userId,
				DeletedAt: time.Now(),
				ExpireAt:  time.Now().Add(7 * 24 * time.Hour),
			}); err != nil {
				return err
			}

		}

		return nil
	})
}

func (s *fileService) CreateFileInfo(file *domain.File) error {
	return s.fileRepo.CreateFile(file)
}

func (s *fileService) GetRecentFiles(userId int, timeRange string) ([]*RecentFile, error) {
	var since time.Time
	now := time.Now()
	switch timeRange {
	case "today":
		since = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	case "week":
		weekday := int(now.Weekday())
		if weekday == 0 { // 周日
			weekday = 7
		}
		// 计算本周一的日期（weekday-1 天前）
		daysToSubtract := weekday - 1
		since = now.AddDate(0, 0, -daysToSubtract)
		since = time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, since.Location())
	case "month":
		since = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	default:
		since = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()) // 默认读取今天的
	}
	files, err := s.fileRepo.GetRecentFiles(userId, since)
	if err != nil {
		return nil, err
	}

	resultMap := make(map[string]*RecentFile)
	// result 存储最终按日期分组的结果。
	var result []*RecentFile

	//将查询到的文件按照 日期分组，每一天生成一个 RecentFile 对象，包含该天的文件列表。
	for _, f := range files {
		day := f.UpdatedAt.Format("2006-01-02")
		// 如果这个day还没有在 resultMap 中出现，就新建一个 RecentFile 并加入 result。
		if _, exist := resultMap[day]; !exist {
			resultMap[day] = &RecentFile{
				Date:  day,
				Range: timeRange,
				Files: []FileBrief{},
			}
			result = append(result, resultMap[day])
		}
		// 对已经创建的RecentFile对象修改（返回值是指针类型）: 把文件信息封装成 FileBrief，追加到 Files 列表。
		parentId := ""
		if f.ParentId.Valid {
			parentId = f.ParentId.String
		}
		thumbURL := s.ResolveThumbnailURL(context.Background(), &f)
		resultMap[day].Files = append(resultMap[day].Files, FileBrief{
			Id:           f.Id,
			Name:         f.Name,
			ParentId:     parentId,
			IsDir:        f.IsDir,
			Size:         f.Size,
			SizeStr:      f.SizeStr,
			Extension:    f.FileExtension,
			FileURL:      "",
			ThumbnailURL: thumbURL,
			CreatedAt:    f.CreatedAt.Format(time.RFC3339),
			Modified:     f.UpdatedAt.Format("15:04"),
		})
	}
	return result, nil
}

func (s *fileService) GetFilePath(file *domain.File) (string, error) {
	if !file.ParentId.Valid || file.ParentId.String == "" {
		return "/" + file.Name, nil
	}

	// 用递归 CTE 一次查询所有祖先目录名（从根到直接父节点）
	names, err := s.fileRepo.GetAncestorNames(context.Background(), file.Id)
	if err != nil {
		return "", err
	}

	// CTE 返回的是从文件自底向上的祖先链，需要反转以得到从根向下的路径
	for i, j := 0, len(names)-1; i < j; i, j = i+1, j-1 {
		names[i], names[j] = names[j], names[i]
	}

	return "/" + strings.Join(names, "/"), nil
}

// 判断文件类型是否可预览
func getPreviewType(extension string) (bool, string) {
	return filetypes.Previewable(extension)
}

func (s *fileService) PreviewFile(userId int, fileId string) (*FilePreview, error) {
	// 获取文件信息
	file, err := s.fileRepo.GetFileById(fileId)
	if err != nil {
		return nil, errors.New("文件不存在")
	}

	// 检查文件所有权
	if file.UserId != userId {
		return nil, errors.New("无权限访问该文件")
	}

	// 检查是否为文件夹
	if file.IsDir {
		return nil, errors.New("文件夹无法预览")
	}

	// 检查文件是否已删除
	if file.IsDeleted {
		return nil, errors.New("文件已删除")
	}

	// 获取文件路径
	filePath, err := s.GetFilePath(file)
	if err != nil {
		filePath = "/" + file.Name
	}

	// 判断文件类型和是否可预览
	canPreview, previewType := getPreviewType(file.FileExtension)

	// 私有桶：一律返回 inline 预签名 URL（可预览类型可防止浏览器弹出下载）
	previewFileURL := ""
	if !file.IsDir && file.OssObjectKey != "" && s.minio != nil {
		if u, err := s.minio.PresignedGetPreviewURL(context.Background(), file.OssObjectKey, presignedFileURLTTL); err == nil {
			previewFileURL = u
		}
	}
	thumbURL := ""
	if !file.IsDir && file.OssObjectKey != "" && s.minio != nil && file.ThumbnailURL != "" && file.ThumbnailURL != file.FileURL {
		thumbURL = s.minio.PresignStoredObjectURL(context.Background(), file.ThumbnailURL, presignedThumbURLTTL)
	}

	// Office 文档：用预签名 URL 构建 Office Online 查看链接
	// 注意：需要 MinIO 能被公网访问，否则微软服务器无法获取文件
	officePreviewURL := ""
	if previewType == "office" {
		officePreviewURL = buildOfficePreviewURL(previewFileURL)
	}

	return &FilePreview{
		Id:               file.Id,
		Name:             file.Name,
		Size:             file.Size,
		SizeStr:          file.SizeStr,
		Extension:        file.FileExtension,
		FileURL:          previewFileURL,
		ThumbnailURL:     thumbURL,
		CanPreview:       canPreview,
		PreviewType:      previewType,
		OfficePreviewURL: officePreviewURL,
		Modified:         file.UpdatedAt.Format(time.RFC3339),
		FilePath:         filePath,
	}, nil
}

func buildOfficePreviewURL(fileURL string) string {
	if strings.TrimSpace(fileURL) == "" {
		return ""
	}
	return "https://view.officeapps.live.com/op/view.aspx?src=" + url.QueryEscape(fileURL) + "&wdAr=1.3333333333333333"
}

// UploadFile 小文件上传
func (s *fileService) SearchFiles(userId int, keyword, parentId string, page, pageSize int) ([]FileItem, int64, error) {
	offset := (page - 1) * pageSize

	query := s.db.Model(&domain.File{}).Where("user_id = ? AND is_deleted = ?", userId, false)

	if parentId != "" {
		query = query.Where("parent_id = ?", parentId)
	}

	if keyword != "" {
		kw := strings.TrimSpace(keyword)
		if kw != "" {
			ext := strings.TrimPrefix(strings.ToLower(kw), ".")
			extTypes := []string{"jpg", "jpeg", "png", "gif", "bmp", "webp", "svg",
				"mp4", "avi", "mov", "wmv", "flv", "mkv", "webm",
				"mp3", "wav", "flac", "aac", "ogg", "m4a",
				"pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx",
				"txt", "md", "csv", "json", "xml", "zip", "rar", "7z"}
			isExt := false
			for _, e := range extTypes {
				if ext == e {
					isExt = true
					break
				}
			}
			if isExt {
				query = query.Where("file_extension = ?", ext)
			} else {
				query = query.Where("name LIKE ?", "%"+kw+"%")
			}
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var files []domain.File
	if err := query.Order("is_dir DESC, name ASC").Offset(offset).Limit(pageSize).Find(&files).Error; err != nil {
		return nil, 0, err
	}

	var fileItems []FileItem
	for _, file := range files {
		parentId := ""
		if file.ParentId.Valid {
			parentId = file.ParentId.String
		}
		thumbURL := s.ResolveThumbnailURL(context.Background(), &file)
		fileItems = append(fileItems, FileItem{
			Id:           file.Id,
			Name:         file.Name,
			ParentId:     parentId,
			IsDir:        file.IsDir,
			Size:         file.Size,
			SizeStr:      file.SizeStr,
			Extension:    file.FileExtension,
			CreatedAt:    file.CreatedAt.Format(time.RFC3339),
			Modified:     file.UpdatedAt.Format(time.RFC3339),
			FileURL:      "",
			ThumbnailURL: thumbURL,
		})
	}

	return fileItems, total, nil
}

// GetFolderTree  获取文件夹树结构
func (s *fileService) GetFolderTree(ctx context.Context, userId int) ([]FolderNode, error) {
	folders, err := s.fileRepo.GetAllFolders(ctx, userId)
	if err != nil {
		return nil, err
	}

	// 构建 map: id -> node
	nodeMap := make(map[string]*FolderNode)

	var rootId string

	for _, f := range folders {
		if f.Name == "/" && !f.ParentId.Valid {
			rootId = f.Id
		}
		nodeMap[f.Id] = &FolderNode{
			ID:       f.Id,
			Name:     f.Name,
			ParentID: nullToString(f.ParentId),
			Children: []*FolderNode{},
		}
	}

	root := nodeMap[rootId]

	if root == nil {
		return nil, errors.New("未找到根目录")
	}

	// 组装目录树
	for _, node := range nodeMap {
		if node.ID == root.ID {
			continue
		}

		parentNode, ok := nodeMap[node.ParentID]
		if ok {
			parentNode.Children = append(parentNode.Children, node)
		}
	}
	return []FolderNode{*root}, nil
}

func (s *fileService) MoveFile(ctx context.Context, userId int, fileId, targetFolderId string) error {
	if fileId == targetFolderId {
		return errors.New("不能移动到自身")
	}

	file, err := s.fileRepo.GetUserFileByID(userId, fileId)
	if err != nil {
		return errors.New("文件不存在或无权限")
	}
	if isProtectedRootFolder(file) {
		return errors.New("不能移动根目录")
	}
	if err := s.ensureTargetFolder(ctx, userId, targetFolderId); err != nil {
		return err
	}

	currentParentId := nullToString(file.ParentId)
	if currentParentId == targetFolderId {
		return nil
	}
	if file.IsDir {
		isSub, err := s.fileRepo.IsSubFolder(ctx, userId, fileId, targetFolderId)
		if err != nil {
			return err
		}
		if isSub {
			return errors.New("不能移动到子文件夹")
		}
	}
	exists, err := s.fileRepo.CheckDuplicateName(userId, targetFolderId, file.Name)
	if err != nil {
		return err
	}
	if exists {
		typeStr := "文件夹"
		if !file.IsDir {
			typeStr = "文件"
		}
		return errors.New("目标目录下已有同名的" + typeStr)
	}
	// 更新 parentId
	return s.fileRepo.UpdateParent(ctx, userId, fileId, targetFolderId)
}

func (s *fileService) PreviewStream(ctx context.Context, userId int, fileId string) (io.ReadCloser, *domain.File, error) {
	return s.Download(ctx, userId, fileId)
}

// GetDuplicateFiles finds duplicate files based on SHA-256 hash for the user.
func (s *fileService) GetDuplicateFiles(ctx context.Context, userId int) ([]DuplicateGroup, int64, error) {
	type hashGroup struct {
		FileHash string
		Cnt      int
	}
	var groups []hashGroup
	err := s.db.Model(&domain.File{}).
		Select("file_hash, COUNT(*) as cnt").
		Where("user_id = ? AND is_deleted = ? AND is_dir = ?", userId, false, false).
		Where("file_hash IS NOT NULL AND file_hash != ''").
		Group("file_hash").
		Having("cnt > 1").
		Find(&groups).Error
	if err != nil {
		return nil, 0, err
	}
	if len(groups) == 0 {
		return nil, 0, nil
	}

	var hashes []string
	for _, g := range groups {
		hashes = append(hashes, g.FileHash)
	}

	var dupFiles []domain.File
	err = s.db.Where("user_id = ? AND is_deleted = ? AND file_hash IN ?", userId, false, hashes).
		Order("file_hash, created_at ASC").
		Find(&dupFiles).Error
	if err != nil {
		return nil, 0, err
	}

	// Group files by hash
	fileMap := make(map[string][]domain.File)
	for _, f := range dupFiles {
		fileMap[f.FileHash] = append(fileMap[f.FileHash], f)
	}

	var result []DuplicateGroup
	var totalWasted int64
	for _, hash := range hashes {
		files := fileMap[hash]
		if len(files) < 2 {
			continue
		}
		var items []FileItem
		for _, f := range files {
			pid := ""
			if f.ParentId.Valid {
				pid = f.ParentId.String
			}
			items = append(items, FileItem{
				Id:        f.Id,
				Name:      f.Name,
				ParentId:  pid,
				IsDir:     f.IsDir,
				Size:      f.Size,
				SizeStr:   f.SizeStr,
				Extension: f.FileExtension,
				CreatedAt: f.CreatedAt.Format(time.RFC3339),
				Modified:  f.UpdatedAt.Format(time.RFC3339),
			})
		}
		wasted := files[0].Size * int64(len(files)-1)
		totalWasted += wasted
		result = append(result, DuplicateGroup{
			FileHash:    hash,
			FileSize:    files[0].Size,
			SizeStr:     files[0].SizeStr,
			Count:       len(files),
			WastedSpace: wasted,
			WastedStr:   utils.FormatFileSize(wasted),
			Files:       items,
		})
	}

	return result, totalWasted, nil
}

type BatchItemError struct {
	FileID string `json:"fileId"`
	Error  string `json:"error"`
}

type BatchOpResult struct {
	Succeeded int              `json:"succeeded"`
	Failed    int              `json:"failed"`
	Errors    []BatchItemError `json:"errors,omitempty"`
}

const maxBatchOpItems = 200
const maxEnsureFolderDepth = 20

func normalizeBatchIDs(fileIds []string) ([]string, error) {
	out := make([]string, 0, len(fileIds))
	seen := make(map[string]struct{}, len(fileIds))
	for _, raw := range fileIds {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil, errors.New("请选择至少一个文件或文件夹")
	}
	if len(out) > maxBatchOpItems {
		return nil, errors.New("单次最多操作 200 项")
	}
	return out, nil
}

func (s *fileService) BatchDelete(userId int, fileIds []string) (*BatchOpResult, error) {
	ids, err := normalizeBatchIDs(fileIds)
	if err != nil {
		return nil, err
	}
	res := &BatchOpResult{}
	for _, id := range ids {
		if delErr := s.Delete(id, userId); delErr != nil {
			res.Failed++
			res.Errors = append(res.Errors, BatchItemError{FileID: id, Error: delErr.Error()})
			continue
		}
		res.Succeeded++
	}
	return res, nil
}

func (s *fileService) BatchMove(ctx context.Context, userId int, fileIds []string, targetFolderId string) (*BatchOpResult, error) {
	ids, err := normalizeBatchIDs(fileIds)
	if err != nil {
		return nil, err
	}
	if err := s.ensureTargetFolder(ctx, userId, targetFolderId); err != nil {
		return nil, err
	}
	res := &BatchOpResult{}
	for _, id := range ids {
		if moveErr := s.MoveFile(ctx, userId, id, targetFolderId); moveErr != nil {
			res.Failed++
			res.Errors = append(res.Errors, BatchItemError{FileID: id, Error: moveErr.Error()})
			continue
		}
		res.Succeeded++
	}
	return res, nil
}

func parseRelativeFolderSegments(relativePath string) ([]string, error) {
	normalized := strings.ReplaceAll(strings.TrimSpace(relativePath), "\\", "/")
	normalized = strings.Trim(normalized, "/")
	if normalized == "" {
		return nil, nil
	}
	rawParts := strings.Split(normalized, "/")
	parts := make([]string, 0, len(rawParts))
	for _, seg := range rawParts {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." {
			return nil, errors.New("非法的文件夹路径")
		}
		if err := validateFileName(seg); err != nil {
			return nil, err
		}
		parts = append(parts, seg)
	}
	if len(parts) > maxEnsureFolderDepth {
		return nil, errors.New("目录层级过深（最多 20 层）")
	}
	return parts, nil
}

func (s *fileService) EnsureFolderPath(ctx context.Context, userId int, parentId string, relativePath string) (string, int, error) {
	parentId = strings.TrimSpace(parentId)
	if err := s.ensureTargetFolder(ctx, userId, parentId); err != nil {
		return "", 0, err
	}
	segments, err := parseRelativeFolderSegments(relativePath)
	if err != nil {
		return "", 0, err
	}
	curParent := parentId
	createdCount := 0
	for _, seg := range segments {
		existing, err := s.fileRepo.GetFileByParentAndName(ctx, userId, curParent, seg)
		if err != nil {
			return "", createdCount, err
		}
		if existing != nil {
			if !existing.IsDir {
				return "", createdCount, errors.New("路径中存在同名文件: " + seg)
			}
			curParent = existing.Id
			continue
		}
		folder, createErr := s.fileRepo.CreateFolder(userId, seg, curParent)
		if createErr != nil {
			// Handle concurrent folder creation idempotently.
			existing, lookupErr := s.fileRepo.GetFileByParentAndName(ctx, userId, curParent, seg)
			if lookupErr == nil && existing != nil && existing.IsDir {
				curParent = existing.Id
				continue
			}
			return "", createdCount, createErr
		}
		createdCount++
		curParent = folder.Id
	}
	return curParent, createdCount, nil
}

func nullToString(ns sql.NullString) string {
	if ns.Valid {
		return ns.String
	}
	return ""
}

func nullableParentID(parentId string) sql.NullString {
	parentId = strings.TrimSpace(parentId)
	return sql.NullString{String: parentId, Valid: parentId != ""}
}

func validateFileName(name string) error {
	if name == "" {
		return errors.New("名称不能为空")
	}
	if name == "/" {
		return errors.New("名称不能为根目录")
	}
	if strings.ContainsAny(name, `/\`) {
		return errors.New("名称不能包含路径分隔符")
	}
	return nil
}

func isProtectedRootFolder(file *domain.File) bool {
	return file != nil && file.IsDir && file.Name == "/" && !file.ParentId.Valid
}

func (s *fileService) ensureTargetFolder(ctx context.Context, userId int, targetFolderId string) error {
	if strings.TrimSpace(targetFolderId) == "" {
		return nil
	}
	target, err := s.fileRepo.GetUserFileByID(userId, targetFolderId)
	if err != nil {
		return errors.New("目标文件夹不存在或无权限")
	}
	if !target.IsDir {
		return errors.New("目标不是文件夹")
	}
	return nil
}
