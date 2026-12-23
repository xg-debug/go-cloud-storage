package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"strings"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"gorm.io/gorm"

	contracts "go-cloud-storage/backend/pkg/contracts"
	"go-cloud-storage/backend/pkg/filetypes"
	ports "go-cloud-storage/backend/pkg/ports"
	repository "go-cloud-storage/backend/internal/modules/share/adapters/repository"
	domain "go-cloud-storage/backend/internal/modules/share/domain"
)

var (
	ErrExtractCodeWrong = errors.New("提取码错误")
	ErrShareExpired     = errors.New("分享已过期")
	ErrShareNotFound    = errors.New("分享不存在")
)

// ShareFileReader keeps metadata ownership with file module.
type ShareFileReader interface {
	GetUserFileByID(int, string) (*contracts.FileMetadata, error)
	GetFileByIds([]string) ([]contracts.FileMetadata, error)
}

// ShareFolderReader is implemented in bootstrap to authorize and browse shared folder subtrees.
type ShareFolderReader interface {
	ListFolderChildren(ctx context.Context, userID int, folderID string, page, pageSize int) ([]contracts.FileMetadata, int64, error)
	IsWithinFolder(ctx context.Context, userID int, rootFolderID, targetID string) (bool, error)
}

type SharedFolderItem struct {
	Id          string `json:"id"`
	Name        string `json:"name"`
	IsDir       bool   `json:"isDir"`
	Size        int64  `json:"size"`
	SizeStr     string `json:"sizeStr"`
	FileType    string `json:"fileType"`
	CanPreview  bool   `json:"canPreview"`
	PreviewType string `json:"previewType"`
	UpdatedAt   string `json:"updatedAt"`
}

type SharedBreadcrumb struct {
	Id   string `json:"id"`
	Name string `json:"name"`
}

type SharedFolderListing struct {
	FolderId    string             `json:"folderId"`
	FolderName  string             `json:"folderName"`
	Items       []SharedFolderItem `json:"items"`
	Total       int64              `json:"total"`
	Breadcrumbs []SharedBreadcrumb `json:"breadcrumbs"`
}

type SharedFilePreview struct {
	FileId           string `json:"fileId"`
	FileName         string `json:"fileName"`
	FileSize         int64  `json:"fileSize"`
	FileType         string `json:"fileType"`
	CanPreview       bool   `json:"canPreview"`
	PreviewType      string `json:"previewType"`
	FileURL          string `json:"fileUrl"`
	OfficePreviewURL string `json:"officePreviewUrl"`
}

type ShareService interface {
	CreateShare(userId int, fileId string, expireDays int, extractionCode string) (*domain.Share, error)
	GetUserShares(userId int, page, pageSize int) ([]*ShareItem, int64, error)
	GetShareDetail(userId int, shareId int) (*ShareDetail, error)
	CancelShare(userId int, shareId int) error
	AccessShare(shareToken string, extractionCode string) (*ShareAccessResponse, error)
	ListSharedFolder(shareToken string, extractionCode string, folderID string, page, pageSize int) (*SharedFolderListing, error)
	PreviewSharedFile(shareToken string, extractionCode string, fileID string) (*SharedFilePreview, error)
	DownloadSharedFile(shareToken string, extractionCode string, fileID ...string) (string, error)
	UpdateShare(shareID int, userID int, extractionCode string, expireDays int) error
}

type shareService struct {
	notifier  ShareNotifier
	shareRepo repository.ShareRepository
	fileRepo  ShareFileReader
	minio     ports.Storage
}

type ShareNotifier interface {
	CreateFileShareNotification(uint, string, string) error
}

func NewShareService(shareRepo repository.ShareRepository, fileRepo ShareFileReader, minio ports.Storage, notifier ShareNotifier) ShareService {
	return &shareService{
		notifier:  notifier,
		shareRepo: shareRepo,
		fileRepo:  fileRepo,
		minio:     minio,
	}
}

func (s *shareService) CreateShare(userId int, fileId string, expireDays int, extractionCode string) (*domain.Share, error) {
	// 0. 参数校验
	if expireDays < 0 || expireDays > 365 {
		return nil, errors.New("有效期必须在0-365天之间")
	}
	extractionCode = strings.TrimSpace(extractionCode)
	if extractionCode != "" && (len(extractionCode) < 4 || len(extractionCode) > 20) {
		return nil, errors.New("提取码长度须为4-20个字符（不填表示无提取码）")
	}

	// 1. 检查文件/文件夹是否存在（禁止分享根目录）
	file, err := s.fileRepo.GetUserFileByID(userId, fileId)
	if err != nil || file == nil {
		return nil, errors.New("文件不存在")
	}
	if file.IsDir && file.Name == "/" && !file.ParentId.Valid {
		return nil, errors.New("不能分享根目录")
	}

	// 2. 检查是否已经分享过；已过期的旧分享作废后重建
	isShared, existShare := s.shareRepo.IsShared(fileId)
	if isShared {
		if existShare.FileVersion != file.ShareVersion || (existShare.ExpireTime != nil && existShare.ExpireTime.Before(time.Now())) {
			if err := s.shareRepo.Delete(nil, existShare.Id); err != nil {
				return nil, err
			}
		} else {
			return existShare, nil
		}
	}

	// 3. 生成分享Token
	shareToken := uuid.New().String()

	// 4. 计算过期时间
	var expireTime *time.Time
	if expireDays > 0 {
		t := time.Now().AddDate(0, 0, expireDays)
		expireTime = &t
	}

	// 5. 创建分享记录
	share := &domain.Share{
		UserId:         userId,
		FileId:         fileId,
		FileVersion:    file.ShareVersion,
		ShareToken:     shareToken,
		ExtractionCode: &extractionCode,
		ExpireTime:     expireTime,
		AccessCount:    0,
		DownloadCount:  0,
	}

	var created *domain.Share
	if repo, ok := s.shareRepo.(interface {
		CreateShareAndEvent(*domain.Share, string) (*domain.Share, error)
	}); ok {
		created, err = repo.CreateShareAndEvent(share, file.Name)
	} else {
		created, err = s.shareRepo.CreateShare(share)
	}
	if err != nil {
		var duplicate *mysqlDriver.MySQLError
		if errors.As(err, &duplicate) && duplicate.Number == 1062 {
			if ok, winner := s.shareRepo.IsShared(fileId); ok && winner.FileVersion == file.ShareVersion && (winner.ExpireTime == nil || winner.ExpireTime.After(time.Now())) {
				return winner, nil
			}
		}
		return nil, err
	}
	if s.notifier != nil {
		if err := s.notifier.CreateFileShareNotification(uint(userId), file.Name, created.ShareToken); err != nil {
			slog.Warn("share created but notification failed", "userID", userId, "error", err)
		}
	}
	return created, nil
}

type ShareItem struct {
	Id            int       `json:"id"`
	FileName      string    `json:"fileName"`
	FileSize      int64     `json:"fileSize"`
	FileType      string    `json:"fileType"`
	IsDir         bool      `json:"isDir"`
	ShareToken    string    `json:"shareToken"`
	ShareUrl      string    `json:"shareUrl"`
	ExtractCode   string    `json:"extractCode"`
	ExpireAt      string    `json:"expireAt"`
	CreatedAt     time.Time `json:"createdAt"`
	AccessCount   int       `json:"accessCount"`
	DownloadCount int       `json:"downloadCount"`
	Status        string    `json:"status"` // active, expired
}

func (s *shareService) GetUserShares(userId int, page, pageSize int) ([]*ShareItem, int64, error) {
	shares, total, err := s.shareRepo.GetUserShares(userId, page, pageSize)
	if err != nil {
		return nil, 0, err
	}

	if len(shares) == 0 {
		return []*ShareItem{}, total, nil
	}

	// 批量查询：收集所有 fileId，一次查询获取所有文件
	fileIds := make([]string, len(shares))
	for i, share := range shares {
		fileIds[i] = share.FileId
	}

	files, err := s.fileRepo.GetFileByIds(fileIds)
	if err != nil {
		return nil, 0, err
	}

	fileMap := make(map[string]contracts.FileMetadata, len(files))
	for _, f := range files {
		fileMap[f.Id] = f
	}

	result := make([]*ShareItem, 0, len(shares))
	for _, share := range shares {
		file, ok := fileMap[share.FileId]
		if !ok || file.UserId != userId || file.IsDeleted || share.FileVersion != file.ShareVersion {
			continue
		}

		status := "active"
		if share.ExpireTime != nil && share.ExpireTime.Before(time.Now()) {
			status = "expired"
		}

		extractCode := share.GetExtractionCode()

		fileType := filetypes.Category(file.FileExtension)
		if file.IsDir {
			fileType = "folder"
		}
		result = append(result, &ShareItem{
			Id:            share.Id,
			FileName:      file.Name,
			FileSize:      file.Size,
			FileType:      fileType,
			IsDir:         file.IsDir,
			ShareToken:    share.ShareToken,
			ShareUrl:      fmt.Sprintf("/s/%s", share.ShareToken),
			ExtractCode:   extractCode,
			ExpireAt:      StatusText(share.ExpireTime),
			CreatedAt:     share.CreatedAt,
			AccessCount:   share.AccessCount,
			DownloadCount: share.DownloadCount,
			Status:        status,
		})
	}

	return result, total, nil
}

func StatusText(ExpireAt *time.Time) string {

	if ExpireAt == nil {
		return "永久有效"
	}

	diff := time.Until(*ExpireAt).Hours() / 24

	if diff > 0 {
		return fmt.Sprintf("%d天后过期", int(math.Ceil(diff)))
	}

	return "已过期"
}

type ShareDetail struct {
	Id            int        `json:"id"`
	FileName      string     `json:"fileName"`
	FileSize      int64      `json:"fileSize"`
	FileType      string     `json:"fileType"`
	IsDir         bool       `json:"isDir"`
	ShareToken    string     `json:"shareToken"`
	ShareUrl      string     `json:"shareUrl"`
	ExtractCode   string     `json:"extractCode"`
	CreatedAt     time.Time  `json:"createdAt"`
	ExpireAt      *time.Time `json:"expireAt"`
	AccessCount   int        `json:"accessCount"`
	DownloadCount int        `json:"downloadCount"`
}

func (s *shareService) GetShareDetail(userId int, shareId int) (*ShareDetail, error) {
	share, err := s.shareRepo.GetShareByID(shareId)
	if err != nil {
		return nil, err
	}

	if share.UserId != userId {
		return nil, errors.New("无权查看此分享")
	}

	file, err := s.fileRepo.GetUserFileByID(userId, share.FileId)
	if err != nil || file == nil || file.IsDeleted || file.ShareVersion != share.FileVersion {
		return nil, errors.New("文件不存在")
	}

	extractCode := share.GetExtractionCode()
	fileType := filetypes.Category(file.FileExtension)
	if file.IsDir {
		fileType = "folder"
	}

	return &ShareDetail{
		Id:            share.Id,
		FileName:      file.Name,
		FileSize:      file.Size,
		FileType:      fileType,
		IsDir:         file.IsDir,
		ShareToken:    share.ShareToken,
		ShareUrl:      fmt.Sprintf("/s/%s", share.ShareToken),
		ExtractCode:   extractCode,
		CreatedAt:     share.CreatedAt,
		ExpireAt:      share.ExpireTime,
		AccessCount:   share.AccessCount,
		DownloadCount: share.DownloadCount,
	}, nil
}

func (s *shareService) CancelShare(userId int, shareId int) error {
	share, err := s.shareRepo.GetShareByID(shareId)
	if err != nil {
		return err
	}

	if share.UserId != userId {
		return errors.New("无权取消此分享")
	}

	return s.shareRepo.Delete(nil, shareId)
}

type ShareAccessResponse struct {
	ShareToken       string             `json:"shareToken"`
	FileName         string             `json:"fileName"`
	FileSize         int64              `json:"fileSize"`
	FileType         string             `json:"fileType"`
	IsDir            bool               `json:"isDir"`
	FolderId         string             `json:"folderId,omitempty"`
	Items            []SharedFolderItem `json:"items,omitempty"`
	Total            int64              `json:"total,omitempty"`
	UpdatedAt        time.Time          `json:"updatedAt"`
	ExpireAt         *time.Time         `json:"expireAt"`
	DownloadUrl      string             `json:"downloadUrl"`
	FileURL          string             `json:"fileUrl"`
	ThumbnailURL     string             `json:"thumbnailUrl"`
	CanPreview       bool               `json:"canPreview"`
	PreviewType      string             `json:"previewType"`
	OfficePreviewURL string             `json:"officePreviewUrl"`
	NeedCode         bool               `json:"needCode"`
}

func (s *shareService) loadVerifiedShare(shareToken, inputCode string, requireCode bool) (*domain.Share, *contracts.FileMetadata, error) {
	share, err := s.shareRepo.GetShareByToken(shareToken)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrShareNotFound
		}
		return nil, nil, err
	}
	if share.ExpireTime != nil && share.ExpireTime.Before(time.Now()) {
		return nil, nil, ErrShareExpired
	}
	file, err := s.fileRepo.GetUserFileByID(share.UserId, share.FileId)
	if err != nil || file == nil || file.IsDeleted || file.ShareVersion != share.FileVersion {
		return nil, nil, errors.New("文件不存在")
	}
	if requireCode && share.GetExtractionCode() != "" && share.GetExtractionCode() != inputCode {
		return nil, nil, ErrExtractCodeWrong
	}
	return share, file, nil
}

func toSharedFolderItem(f contracts.FileMetadata) SharedFolderItem {
	fileType := filetypes.Category(f.FileExtension)
	canPreview, previewType := false, ""
	if f.IsDir {
		fileType = "folder"
	} else {
		canPreview, previewType = filetypes.Previewable(f.FileExtension)
	}
	return SharedFolderItem{
		Id:          f.Id,
		Name:        f.Name,
		IsDir:       f.IsDir,
		Size:        f.Size,
		SizeStr:     f.SizeStr,
		FileType:    fileType,
		CanPreview:  canPreview,
		PreviewType: previewType,
		UpdatedAt:   f.UpdatedAt.Format(time.RFC3339),
	}
}

func (s *shareService) buildRelativeBreadcrumbs(userID int, root *contracts.FileMetadata, target *contracts.FileMetadata) []SharedBreadcrumb {
	crumbs := []SharedBreadcrumb{{Id: target.Id, Name: target.Name}}
	seen := map[string]bool{target.Id: true}
	cur := target
	for i := 0; i < 20 && cur.Id != root.Id && cur.ParentId.Valid && cur.ParentId.String != ""; i++ {
		pid := cur.ParentId.String
		if seen[pid] {
			break
		}
		seen[pid] = true
		parent, err := s.fileRepo.GetUserFileByID(userID, pid)
		if err != nil || parent == nil || parent.IsDeleted {
			break
		}
		crumbs = append([]SharedBreadcrumb{{Id: parent.Id, Name: parent.Name}}, crumbs...)
		cur = parent
		if cur.Id == root.Id {
			break
		}
	}
	if len(crumbs) == 0 || crumbs[0].Id != root.Id {
		return []SharedBreadcrumb{{Id: root.Id, Name: root.Name}}
	}
	return crumbs
}

func (s *shareService) AccessShare(shareToken string, inputCode string) (*ShareAccessResponse, error) {
	share, file, err := s.loadVerifiedShare(shareToken, inputCode, false)
	if err != nil {
		return nil, err
	}

	canPreview, previewType := false, ""
	fileType := filetypes.Category(file.FileExtension)
	if file.IsDir {
		fileType = "folder"
	} else {
		canPreview, previewType = filetypes.Previewable(file.FileExtension)
	}
	downloadURL := fmt.Sprintf("/s/%s/download", shareToken)

	if share.GetExtractionCode() != "" && inputCode == "" {
		return &ShareAccessResponse{
			ShareToken:  shareToken,
			FileName:    file.Name,
			FileSize:    file.Size,
			FileType:    fileType,
			IsDir:       file.IsDir,
			FolderId:    func() string { if file.IsDir { return file.Id }; return "" }(),
			UpdatedAt:   share.UpdatedAt,
			ExpireAt:    share.ExpireTime,
			CanPreview:  canPreview,
			PreviewType: previewType,
			NeedCode:    true,
		}, nil
	}

	if share.GetExtractionCode() != "" && share.GetExtractionCode() != inputCode {
		return nil, ErrExtractCodeWrong
	}

	if err := s.shareRepo.IncrementAccessCount(share.Id); err != nil {
		slog.Error("更新访问计数失败", "error", err, "shareId", share.Id)
	}

	if file.IsDir {
		resp := &ShareAccessResponse{
			ShareToken: shareToken,
			FileName:   file.Name,
			FileSize:   0,
			FileType:   "folder",
			IsDir:      true,
			FolderId:   file.Id,
			UpdatedAt:  share.UpdatedAt,
			ExpireAt:   share.ExpireTime,
			NeedCode:   false,
		}
		if folderReader, ok := s.fileRepo.(ShareFolderReader); ok {
			children, total, err := folderReader.ListFolderChildren(context.Background(), share.UserId, file.Id, 1, 100)
			if err != nil {
				return nil, err
			}
			items := make([]SharedFolderItem, 0, len(children))
			for _, child := range children {
				items = append(items, toSharedFolderItem(child))
			}
			resp.Items = items
			resp.Total = total
		}
		return resp, nil
	}

	// Signed URLs expire no later than the remaining share lifetime. Previously
	// issued URLs cannot be revoked immediately when a share is cancelled.
	previewTTL, err := shareURLTTL(share.ExpireTime, presignedFileURLTTL)
	if err != nil {
		return nil, err
	}
	thumbTTL, err := shareURLTTL(share.ExpireTime, presignedThumbURLTTL)
	if err != nil {
		return nil, err
	}
	previewURL := ""
	thumbURL := ""
	if !file.IsDir && file.OssObjectKey != "" && s.minio != nil {
		if u, err := s.minio.PresignedGetPreviewURL(context.Background(), file.OssObjectKey, previewTTL); err == nil {
			previewURL = u
		}
		if file.ThumbnailURL != "" && file.ThumbnailURL != file.FileURL {
			thumbURL = s.minio.PresignStoredObjectURL(context.Background(), file.ThumbnailURL, thumbTTL)
		}
	}
	officePreviewURL := buildShareOfficePreviewURL(previewURL)

	return &ShareAccessResponse{
		ShareToken:       shareToken,
		FileName:         file.Name,
		FileSize:         file.Size,
		FileType:         filetypes.Category(file.FileExtension),
		UpdatedAt:        share.UpdatedAt,
		ExpireAt:         share.ExpireTime,
		DownloadUrl:      downloadURL,
		FileURL:          previewURL,
		ThumbnailURL:     thumbURL,
		CanPreview:       canPreview,
		PreviewType:      previewType,
		OfficePreviewURL: officePreviewURL,
		NeedCode:         false,
	}, nil
}

func (s *shareService) ListSharedFolder(shareToken string, inputCode string, folderID string, page, pageSize int) (*SharedFolderListing, error) {
	share, root, err := s.loadVerifiedShare(shareToken, inputCode, true)
	if err != nil {
		return nil, err
	}
	if !root.IsDir {
		return nil, errors.New("该分享不是文件夹")
	}
	folderReader, ok := s.fileRepo.(ShareFolderReader)
	if !ok {
		return nil, errors.New("暂不支持浏览文件夹分享")
	}
	targetID := strings.TrimSpace(folderID)
	if targetID == "" {
		targetID = root.Id
	}
	ctx := context.Background()
	allowed, err := folderReader.IsWithinFolder(ctx, share.UserId, root.Id, targetID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, errors.New("无权访问该目录")
	}
	target, err := s.fileRepo.GetUserFileByID(share.UserId, targetID)
	if err != nil || target == nil || target.IsDeleted || !target.IsDir {
		return nil, errors.New("目录不存在")
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 100
	}
	children, total, err := folderReader.ListFolderChildren(ctx, share.UserId, targetID, page, pageSize)
	if err != nil {
		return nil, err
	}
	items := make([]SharedFolderItem, 0, len(children))
	for _, child := range children {
		items = append(items, toSharedFolderItem(child))
	}
	return &SharedFolderListing{
		FolderId:    target.Id,
		FolderName:  target.Name,
		Items:       items,
		Total:       total,
		Breadcrumbs: s.buildRelativeBreadcrumbs(share.UserId, root, target),
	}, nil
}

func (s *shareService) PreviewSharedFile(shareToken string, inputCode string, fileID string) (*SharedFilePreview, error) {
	share, root, err := s.loadVerifiedShare(shareToken, inputCode, true)
	if err != nil {
		return nil, err
	}
	targetID := strings.TrimSpace(fileID)
	if !root.IsDir {
		targetID = root.Id
	} else {
		if targetID == "" {
			return nil, errors.New("请指定要预览的文件")
		}
		folderReader, ok := s.fileRepo.(ShareFolderReader)
		if !ok {
			return nil, errors.New("暂不支持预览文件夹内文件")
		}
		allowed, err := folderReader.IsWithinFolder(context.Background(), share.UserId, root.Id, targetID)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, errors.New("无权访问该文件")
		}
	}
	target, err := s.fileRepo.GetUserFileByID(share.UserId, targetID)
	if err != nil || target == nil || target.IsDeleted || target.IsDir {
		return nil, errors.New("文件不存在")
	}
	canPreview, previewType := filetypes.Previewable(target.FileExtension)
	previewURL := ""
	if target.OssObjectKey != "" && s.minio != nil && canPreview {
		ttl, err := shareURLTTL(share.ExpireTime, presignedFileURLTTL)
		if err != nil {
			return nil, err
		}
		if u, err := s.minio.PresignedGetPreviewURL(context.Background(), target.OssObjectKey, ttl); err == nil {
			previewURL = u
		}
	}
	return &SharedFilePreview{
		FileId:           target.Id,
		FileName:         target.Name,
		FileSize:         target.Size,
		FileType:         filetypes.Category(target.FileExtension),
		CanPreview:       canPreview,
		PreviewType:      previewType,
		FileURL:          previewURL,
		OfficePreviewURL: buildShareOfficePreviewURL(previewURL),
	}, nil
}

func (s *shareService) DownloadSharedFile(shareToken string, inputCode string, fileIDs ...string) (string, error) {
	share, root, err := s.loadVerifiedShare(shareToken, inputCode, true)
	if err != nil {
		return "", err
	}
	target := root
	if root.IsDir {
		targetID := ""
		if len(fileIDs) > 0 {
			targetID = strings.TrimSpace(fileIDs[0])
		}
		if targetID == "" {
			return "", errors.New("请选择要下载的文件")
		}
		folderReader, ok := s.fileRepo.(ShareFolderReader)
		if !ok {
			return "", errors.New("暂不支持下载文件夹内文件")
		}
		allowed, err := folderReader.IsWithinFolder(context.Background(), share.UserId, root.Id, targetID)
		if err != nil {
			return "", err
		}
		if !allowed {
			return "", errors.New("无权访问该文件")
		}
		target, err = s.fileRepo.GetUserFileByID(share.UserId, targetID)
		if err != nil || target == nil || target.IsDeleted || target.IsDir {
			return "", errors.New("文件不存在")
		}
	}

	if err := s.shareRepo.IncrementDownloadCount(share.Id); err != nil {
		slog.Error("更新下载计数失败", "error", err, "shareId", share.Id)
	}

	if s.minio != nil {
		ttl, err := shareURLTTL(share.ExpireTime, 10*time.Minute)
		if err != nil {
			return "", err
		}
		return s.minio.PresignedDownloadURL(context.Background(), target.OssObjectKey, target.Name, ttl)
	}
	return target.FileURL, nil
}

func (s *shareService) UpdateShare(shareID int, userID int, extractionCode string, expireDays int) error {
	share, err := s.shareRepo.GetShareByID(shareID)
	if err != nil {
		return errors.New("分享不存在")
	}

	if share.UserId != userID {
		return errors.New("无权限操作此分享")
	}

	if expireDays < 0 || expireDays > 365 {
		return errors.New("有效期必须在0-365天之间")
	}
	extractionCode = strings.TrimSpace(extractionCode)
	if extractionCode != "" && (len(extractionCode) < 4 || len(extractionCode) > 20) {
		return errors.New("提取码长度须为4-20个字符（不填表示无提取码）")
	}

	// Calculate expireTime
	var expireTime *time.Time
	if expireDays > 0 {
		expire := time.Now().AddDate(0, 0, expireDays)
		expireTime = &expire
	}
	// If expireDays == 0, expireTime is nil (permanent)

	// extractionCode 为空字符串表示移除提取码（更新为 NULL）
	var code *string
	if extractionCode != "" {
		code = &extractionCode
	}

	return s.shareRepo.UpdateShareInfo(shareID, code, expireTime)
}

func buildShareOfficePreviewURL(fileURL string) string {
	if strings.TrimSpace(fileURL) == "" {
		return ""
	}
	encoded := url.QueryEscape(fileURL)
	return "https://view.officeapps.live.com/op/view.aspx?src=" + encoded + "&wdAr=1.3333333333333333"
}

const (
	presignedFileURLTTL  = 30 * time.Minute
	presignedThumbURLTTL = 24 * time.Hour
)

func shareURLTTL(expires *time.Time, maximum time.Duration) (time.Duration, error) {
	ttl := maximum
	if expires != nil {
		remaining := time.Until(*expires).Truncate(time.Second)
		if remaining < ttl {
			ttl = remaining
		}
	}
	if ttl < time.Second {
		return 0, ErrShareExpired
	}
	return ttl, nil
}
