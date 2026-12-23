package transport

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"

	cache "go-cloud-storage/backend/pkg/platform/cache"
	"go-cloud-storage/backend/pkg/utils"
	application "go-cloud-storage/backend/internal/modules/file/application"
)

const normalUploadMaxSize int64 = 10 * 1024 * 1024

type FileController struct {
	fileService application.FileService
}

func NewFileController(service application.FileService) *FileController {
	return &FileController{fileService: service}
}

// GetFilesRequest Gin 对 JSON 解析时，json:"xxx" 的名字要和 前端传的字段一致，且大小写敏感。
type GetFilesRequest struct {
	ParentId  string `json:"parentId" form:"parentId"`
	Page      int    `json:"page" form:"page"`
	PageSize  int    `json:"pageSize" form:"pageSize"`
	SortBy    string `json:"sortBy" form:"sortBy"`
	SortOrder string `json:"sortOrder" form:"sortOrder"`
}

type RenameFileRequest struct {
	FileId  string `json:"fileId"`
	NewName string `json:"newName"`
}

type SearchFilesRequest struct {
	Keyword  string `json:"keyword" binding:"required"`
	ParentId string `json:"parentId"`
	Page     int    `json:"page"`
	PageSize int    `json:"pageSize"`
}

func (c *FileController) GetFiles(ctx *gin.Context) {
	var req GetFilesRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "参数错误")
		return
	}
	userId := ctx.GetInt("userId")

	if req.Page <= 0 {
		req.Page = 1
	}
	if req.PageSize <= 0 || req.PageSize > 100 {
		req.PageSize = 20
	}
	files, total, err := c.fileService.GetFiles(ctx, userId, req.ParentId, req.Page, req.PageSize, req.SortBy, req.SortOrder)
	if err != nil {
		utils.Fail(ctx, http.StatusInternalServerError, "查询文件列表失败")
		return
	}

	utils.Success(ctx, gin.H{"list": files, "total": total})
}

func (c *FileController) CreateFolder(ctx *gin.Context) {
	var req struct {
		Name     string `json:"name" binding:"required"`
		ParentId string `json:"parentId"`
	}
	userId := ctx.GetInt("userId")
	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "参数错误")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		utils.Fail(ctx, http.StatusBadRequest, "文件夹名称不能为空")
		return
	}
	folder, err := c.fileService.CreateFolder(userId, req.Name, req.ParentId)
	if err != nil {
		utils.Fail(ctx, http.StatusInternalServerError, "创建文件夹失败")
		return
	}
	utils.Success(ctx, folder)
}

func (c *FileController) Rename(ctx *gin.Context) {
	var req RenameFileRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "参数错误")
		return
	}
	userId := ctx.GetInt("userId")
	err := c.fileService.Rename(userId, req.FileId, req.NewName)
	if err != nil {
		slog.Error("重命名失败", "error", err)
		utils.Fail(ctx, http.StatusBadRequest, "重命名失败")
		return
	}
	utils.Success(ctx, gin.H{"message": "重命名成功"})
}

func (c *FileController) Delete(ctx *gin.Context) {
	fileId := ctx.Param("fileId")
	userId := ctx.GetInt("userId")
	err := c.fileService.Delete(fileId, userId)
	if err != nil {
		slog.Error("删除失败", "error", err)
		utils.Fail(ctx, http.StatusInternalServerError, "删除失败")
		return
	}
	utils.Success(ctx, gin.H{"message": "删除成功"})
}

func (c *FileController) BatchDelete(ctx *gin.Context) {
	var req struct {
		FileIDs []string `json:"fileIds" binding:"required"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "参数错误")
		return
	}
	result, err := c.fileService.BatchDelete(ctx.GetInt("userId"), req.FileIDs)
	if err != nil {
		utils.Fail(ctx, http.StatusBadRequest, err.Error())
		return
	}
	utils.Success(ctx, result)
}

func (c *FileController) BatchMove(ctx *gin.Context) {
	var req struct {
		FileIDs        []string `json:"fileIds" binding:"required"`
		TargetFolderID string   `json:"targetFolderId"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "参数错误")
		return
	}
	result, err := c.fileService.BatchMove(ctx.Request.Context(), ctx.GetInt("userId"), req.FileIDs, req.TargetFolderID)
	if err != nil {
		utils.Fail(ctx, http.StatusBadRequest, err.Error())
		return
	}
	utils.Success(ctx, result)
}

func (c *FileController) EnsureFolderPath(ctx *gin.Context) {
	var req struct {
		ParentID     string `json:"parentId"`
		RelativePath string `json:"relativePath" binding:"required"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "参数错误")
		return
	}
	folderID, createdCount, err := c.fileService.EnsureFolderPath(ctx.Request.Context(), ctx.GetInt("userId"), req.ParentID, req.RelativePath)
	if err != nil {
		utils.Fail(ctx, http.StatusBadRequest, err.Error())
		return
	}
	utils.Success(ctx, gin.H{"folderId": folderID, "createdCount": createdCount})
}

func (c *FileController) GetRecentFiles(ctx *gin.Context) {
	timeRange := ctx.Query("timeRange")
	userId := ctx.GetInt("userId")
	resultMap, err := c.fileService.GetRecentFiles(userId, timeRange)
	if err != nil {
		slog.Error("获取最近文件失败", "error", err)
		utils.Fail(ctx, http.StatusInternalServerError, "获取最近文件失败")
		return
	}
	utils.Success(ctx, resultMap)
}

func (c *FileController) PreviewFile(ctx *gin.Context) {
	fileId := ctx.Param("fileId")
	if fileId == "" {
		utils.Fail(ctx, http.StatusBadRequest, "文件ID不能为空")
		return
	}

	userId := ctx.GetInt("userId")

	previewData, err := c.fileService.PreviewFile(userId, fileId)
	if err != nil {
		slog.Error("获取预览信息失败", "error", err)
		utils.Fail(ctx, http.StatusInternalServerError, "获取预览信息失败")
		return
	}

	// PDF 使用后端代理流式传输，确保 Content-Disposition: inline 生效
	if previewData.PreviewType == "pdf" {
		previewData.ProxyPath = "/file/preview-stream/" + url.PathEscape(fileId)
		previewData.FileURL = previewData.ProxyPath
	}

	utils.Success(ctx, previewData)
}

func (c *FileController) PreviewStream(ctx *gin.Context) {
	fileId := ctx.Param("fileId")
	userId := ctx.GetInt("userId")

	objSize, err := c.fileService.GetObjectSize(ctx, userId, fileId)
	if err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "获取文件信息失败")
		return
	}

	// 支持 Range 请求：视频/PDF 预览可拖动进度、断点续传
	start, end := int64(0), objSize-1
	statusCode := http.StatusOK
	if rangeHeader := ctx.GetHeader("Range"); rangeHeader != "" {
		s, e, rangeStatus, rErr := parseSingleRange(rangeHeader, objSize)
		if rErr != nil {
			if rangeStatus == http.StatusRequestedRangeNotSatisfiable {
				ctx.Header("Content-Range", fmt.Sprintf("bytes */%d", objSize))
				ctx.Status(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			utils.Fail(ctx, http.StatusBadRequest, "无效的 Range 头")
			return
		}
		start, end = s, e
		statusCode = http.StatusPartialContent
	}

	reader, fileInfo, _, err := c.fileService.DownloadRange(ctx, userId, fileId, start, end)
	if err != nil {
		slog.Error("获取文件流失败", "error", err)
		utils.Fail(ctx, http.StatusBadRequest, "获取文件流失败")
		return
	}
	defer reader.Close()

	contentType := mimeTypeByExtension(fileInfo.FileExtension)
	ctx.Header("Content-Type", contentType)
	ctx.Header("Content-Disposition", "inline; filename=\""+url.QueryEscape(fileInfo.Name)+"\"")
	ctx.Header("Accept-Ranges", "bytes")
	ctx.Header("Content-Length", fmt.Sprintf("%d", end-start+1))
	if statusCode == http.StatusPartialContent {
		ctx.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, objSize))
	}
	ctx.Status(statusCode)
	io.Copy(ctx.Writer, reader)
}

func (c *FileController) SearchFiles(ctx *gin.Context) {
	var req SearchFilesRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "参数错误")
		return
	}

	userId := ctx.GetInt("userId")

	// 设置默认分页参数
	if req.Page <= 0 {
		req.Page = 1
	}
	if req.PageSize <= 0 || req.PageSize > 100 {
		req.PageSize = 20
	}

	// 调用服务层搜索文件
	files, total, err := c.fileService.SearchFiles(userId, req.Keyword, req.ParentId, req.Page, req.PageSize)
	if err != nil {
		slog.Error("搜索文件失败", "error", err)
		utils.Fail(ctx, http.StatusInternalServerError, "搜索文件失败")
		return
	}

	// 保存搜索历史到 Redis（异步，不影响响应）
	go saveSearchHistory(userId, req.Keyword)

	utils.Success(ctx, gin.H{"list": files, "total": total})
}

// GetFolderTree 获取文件夹树
func (c *FileController) GetFolderTree(ctx *gin.Context) {
	userId := ctx.GetInt("userId")

	tree, err := c.fileService.GetFolderTree(ctx, userId)
	if err != nil {
		slog.Error("获取文件夹树失败", "error", err)
		utils.Fail(ctx, http.StatusInternalServerError, "获取文件夹树失败")
		return
	}

	utils.Success(ctx, gin.H{"list": tree})
}

// MoveFile 移动文件
func (c *FileController) MoveFile(ctx *gin.Context) {
	var req struct {
		FileId         string `json:"fileId"`
		TargetFolderId string `json:"targetFolderId"`
	}

	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "参数错误")
		return
	}

	userId := ctx.GetInt("userId")

	if err := c.fileService.MoveFile(ctx, userId, req.FileId, req.TargetFolderId); err != nil {
		slog.Error("移动文件失败", "error", err)
		utils.Fail(ctx, http.StatusInternalServerError, "移动文件失败")
		return
	}

	utils.Success(ctx, gin.H{"message": "移动成功"})
}

// GetDownloadInfo 返回下载策略：推荐分块大小、块数、是否支持 Range 等
func (c *FileController) GetDownloadInfo(ctx *gin.Context) {
	fileId := ctx.Param("fileId")
	userId := ctx.GetInt("userId")

	info, err := c.fileService.GetDownloadInfo(ctx, userId, fileId)
	if err != nil {
		slog.Error("获取下载信息失败", "error", err)
		utils.Fail(ctx, http.StatusBadRequest, "获取下载信息失败")
		return
	}
	utils.Success(ctx, info)
}

func (c *FileController) Download(ctx *gin.Context) {
	fileId := ctx.Param("fileId")
	userId := ctx.GetInt("userId")

	rangeHeader := ctx.GetHeader("Range")
	if rangeHeader == "" {
		u, file, err := c.fileService.GetPresignedDownloadURL(ctx, userId, fileId)
		if err != nil {
			utils.Fail(ctx, http.StatusInternalServerError, "生成下载链接失败")
			return
		}
		ctx.Header("Content-Disposition", contentDispositionAttachment(file.Name))
		ctx.Redirect(http.StatusFound, u)
		return
	}

	objSize, err := c.fileService.GetObjectSize(ctx, userId, fileId)
	if err != nil {
		utils.Fail(ctx, http.StatusInternalServerError, "获取文件信息失败")
		return
	}

	// 支持 Range 请求: 客户端可多线程分段下载
	start, end, rangeStatus, err := parseSingleRange(rangeHeader, objSize)
	if err != nil {
		if rangeStatus == http.StatusRequestedRangeNotSatisfiable {
			ctx.Header("Content-Range", fmt.Sprintf("bytes */%d", objSize))
			ctx.Status(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		utils.Fail(ctx, http.StatusBadRequest, "无效的 Range 头")
		return
	}

	reader, fileInfo, infoSize, err := c.fileService.DownloadRange(ctx, userId, fileId, start, end)
	if err != nil {
		utils.Fail(ctx, http.StatusInternalServerError, "下载失败")
		return
	}
	defer reader.Close()

	contentLen := end - start + 1
	ctx.Header("Content-Disposition", contentDispositionAttachment(fileInfo.Name))
	ctx.Header("Content-Type", "application/octet-stream")
	ctx.Header("Content-Length", fmt.Sprintf("%d", contentLen))
	ctx.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, infoSize))
	ctx.Header("Accept-Ranges", "bytes")
	ctx.Status(http.StatusPartialContent)
	io.Copy(ctx.Writer, reader)
}

// CopyFile 复制文件/文件夹
func (c *FileController) CopyFile(ctx *gin.Context) {
	var req struct {
		FileId         string `json:"fileId" binding:"required"`
		TargetFolderId string `json:"targetFolderId"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "参数错误")
		return
	}
	userId := ctx.GetInt("userId")
	if err := c.fileService.CopyFile(ctx, userId, req.FileId, req.TargetFolderId); err != nil {
		slog.Error("复制文件失败", "error", err)
		utils.Fail(ctx, http.StatusInternalServerError, "复制文件失败")
		return
	}
	utils.Success(ctx, gin.H{"message": "复制成功"})
}

// DownloadBatch creates a temporary ZIP object and returns a presigned direct download URL.
func (c *FileController) DownloadBatch(ctx *gin.Context) {
	var req struct {
		FileIds []string `json:"fileIds" binding:"required"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "参数错误")
		return
	}
	if len(req.FileIds) == 0 {
		utils.Fail(ctx, http.StatusBadRequest, "请选择要下载的文件")
		return
	}

	userId := ctx.GetInt("userId")

	result, err := c.fileService.CreateBatchDownload(ctx, userId, req.FileIds)
	if err != nil {
		slog.Error("批量下载失败", "error", err)
		utils.Fail(ctx, http.StatusInternalServerError, "批量下载失败")
		return
	}
	utils.Success(ctx, result)
}

func mimeTypeByExtension(ext string) string {
	if t := mime.TypeByExtension("." + strings.TrimPrefix(strings.ToLower(ext), ".")); t != "" {
		return t
	}
	return "application/octet-stream"
}

func contentDispositionAttachment(fileName string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": fileName})
}

func parseSingleRange(header string, size int64) (int64, int64, int, error) {
	if size <= 0 {
		return 0, 0, http.StatusRequestedRangeNotSatisfiable, fmt.Errorf("empty object")
	}

	const prefix = "bytes="
	if !strings.HasPrefix(header, prefix) {
		return 0, 0, http.StatusBadRequest, fmt.Errorf("range unit must be bytes")
	}

	spec := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if spec == "" || strings.Contains(spec, ",") {
		return 0, 0, http.StatusBadRequest, fmt.Errorf("only a single byte range is supported")
	}

	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, http.StatusBadRequest, fmt.Errorf("invalid byte range")
	}

	startText := strings.TrimSpace(parts[0])
	endText := strings.TrimSpace(parts[1])

	if startText == "" {
		suffixLen, err := strconv.ParseInt(endText, 10, 64)
		if err != nil || suffixLen <= 0 {
			return 0, 0, http.StatusBadRequest, fmt.Errorf("invalid suffix range")
		}
		if suffixLen >= size {
			return 0, size - 1, http.StatusPartialContent, nil
		}
		return size - suffixLen, size - 1, http.StatusPartialContent, nil
	}

	start, err := strconv.ParseInt(startText, 10, 64)
	if err != nil || start < 0 {
		return 0, 0, http.StatusBadRequest, fmt.Errorf("invalid range start")
	}
	if start >= size {
		return 0, 0, http.StatusRequestedRangeNotSatisfiable, fmt.Errorf("range start past object")
	}

	end := size - 1
	if endText != "" {
		parsedEnd, err := strconv.ParseInt(endText, 10, 64)
		if err != nil || parsedEnd < 0 {
			return 0, 0, http.StatusBadRequest, fmt.Errorf("invalid range end")
		}
		end = parsedEnd
	}
	if start > end {
		return 0, 0, http.StatusRequestedRangeNotSatisfiable, fmt.Errorf("range start after end")
	}
	if end >= size {
		end = size - 1
	}

	return start, end, http.StatusPartialContent, nil
}

func isSHA256Hex(v string) bool {
	if len(v) != 64 {
		return false
	}
	for _, c := range v {
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			continue
		}
		return false
	}
	return true
}

func saveSearchHistory(userId int, keyword string) {
	client := cache.GetClient()
	if client == nil {
		return
	}
	key := fmt.Sprintf("search_history:%d", userId)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := client.ZAdd(ctx, key, &redis.Z{Score: float64(time.Now().Unix()), Member: keyword}).Err(); err != nil {
		slog.Error("保存搜索历史失败", "error", err)
	}
	// 只保留最近50条
	if err := client.ZRemRangeByRank(ctx, key, 0, -51).Err(); err != nil {
		slog.Error("清理搜索历史失败", "error", err)
	}
	// 设置过期时间30天
	client.Expire(ctx, key, 30*24*time.Hour)
}

// GetSearchHistory 获取搜索历史
func (c *FileController) GetSearchHistory(ctx *gin.Context) {
	userId := ctx.GetInt("userId")
	client := cache.GetClient()
	if client == nil {
		utils.Success(ctx, gin.H{"list": []string{}})
		return
	}

	key := fmt.Sprintf("search_history:%d", userId)
	ctxBg, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	results, err := client.ZRevRange(ctxBg, key, 0, 9).Result()
	if err != nil {
		slog.Error("获取搜索历史失败", "error", err)
		utils.Success(ctx, gin.H{"list": []string{}})
		return
	}
	utils.Success(ctx, gin.H{"list": results})
}

// DeleteSearchHistory 删除搜索历史
// GetDuplicateFiles returns duplicate file groups for the user
func (c *FileController) GetDuplicateFiles(ctx *gin.Context) {
	userId := ctx.GetInt("userId")
	groups, totalWasted, err := c.fileService.GetDuplicateFiles(ctx, userId)
	if err != nil {
		utils.Fail(ctx, http.StatusInternalServerError, "扫描重复文件失败")
		return
	}
	utils.Success(ctx, gin.H{"groups": groups, "totalWasted": totalWasted})
}

func (c *FileController) DeleteSearchHistory(ctx *gin.Context) {
	userId := ctx.GetInt("userId")
	client := cache.GetClient()
	if client == nil {
		utils.Success(ctx, nil)
		return
	}

	keyword := ctx.Query("keyword")
	key := fmt.Sprintf("search_history:%d", userId)
	ctxBg, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if keyword != "" {
		if err := client.ZRem(ctxBg, key, keyword).Err(); err != nil {
			slog.Error("删除搜索历史失败", "error", err)
		}
	} else {
		if err := client.Del(ctxBg, key).Err(); err != nil {
			slog.Error("清空搜索历史失败", "error", err)
		}
	}
	utils.Success(ctx, nil)
}
