package transport

import (
	"errors"
	"log/slog"
	"strconv"

	"github.com/gin-gonic/gin"

	middleware "go-cloud-storage/backend/pkg/httpmiddleware"
	"go-cloud-storage/backend/pkg/utils"
	application "go-cloud-storage/backend/internal/modules/share/application"
)

type ShareController struct {
	shareService   application.ShareService
	bruteProtector *middleware.ShareBruteProtector
}

func NewShareController(shareService application.ShareService, protector *middleware.ShareBruteProtector) *ShareController {
	return &ShareController{
		shareService:   shareService,
		bruteProtector: protector,
	}
}

// CreateShare 创建分享
func (c *ShareController) CreateShare(ctx *gin.Context) {
	userId := ctx.GetInt("userId")

	var req struct {
		FileId         string `json:"file_id" binding:"required"`
		ExtractionCode string `json:"extraction_code"`
		ExpireDays     int    `json:"expire_days"` // 0表示永久有效
	}

	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, 400, "参数错误")
		return
	}

	share, err := c.shareService.CreateShare(userId, req.FileId, req.ExpireDays, req.ExtractionCode)
	if err != nil {
		slog.Error("创建分享失败", "error", err)
		utils.Fail(ctx, 500, "创建分享失败")
		return
	}
	utils.Success(ctx, share)
}

// GetUserShares 获取用户的分享列表
func (c *ShareController) GetUserShares(ctx *gin.Context) {
	userId := ctx.GetInt("userId")
	page, _ := strconv.Atoi(ctx.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(ctx.DefaultQuery("pageSize", "20"))

	shares, total, err := c.shareService.GetUserShares(userId, page, pageSize)
	if err != nil {
		slog.Error("获取分享列表失败", "error", err)
		utils.Fail(ctx, 500, "获取分享列表失败")
		return
	}
	utils.Success(ctx, gin.H{"list": shares, "total": total})
}

// GetShareDetail 获取分享详情
func (c *ShareController) GetShareDetail(ctx *gin.Context) {
	shareId, err := strconv.Atoi(ctx.Param("shareId"))
	if err != nil {
		utils.Fail(ctx, 400, "无效的分享ID")
		return
	}

	userId := ctx.GetInt("userId")

	share, err := c.shareService.GetShareDetail(userId, shareId)
	if err != nil {
		slog.Error("获取分享详情失败", "error", err)
		utils.Fail(ctx, 500, "获取分享详情失败")
		return
	}
	utils.Success(ctx, share)
}

// CancelShare 取消分享
func (c *ShareController) CancelShare(ctx *gin.Context) {
	shareId, err := strconv.Atoi(ctx.Param("shareId"))
	if err != nil {
		utils.Fail(ctx, 400, "无效的分享ID")
		return
	}

	userId := ctx.GetInt("userId")

	err = c.shareService.CancelShare(userId, shareId)
	if err != nil {
		slog.Error("取消分享失败", "error", err)
		utils.Fail(ctx, 500, "取消分享失败")
		return
	}

	utils.Success(ctx, nil)
}

// UpdateShare 更新分享设置
func (c *ShareController) UpdateShare(ctx *gin.Context) {
	shareId, err := strconv.Atoi(ctx.Param("shareId"))
	if err != nil {
		utils.Fail(ctx, 400, "无效的分享ID")
		return
	}
	userId := ctx.GetInt("userId")

	var req struct {
		ExtractionCode string `json:"extraction_code"`
		ExpireDays     int    `json:"expire_days"` // 0表示永久有效
	}

	if err := ctx.ShouldBindJSON(&req); err != nil {
		utils.Fail(ctx, 400, "参数错误")
		return
	}

	err = c.shareService.UpdateShare(shareId, userId, req.ExtractionCode, req.ExpireDays)
	if err != nil {
		slog.Error("更新分享失败", "error", err)
		utils.Fail(ctx, 500, "更新分享失败")
		return
	}
	utils.Success(ctx, nil)
}

// AccessShare 访问分享（通过分享链接）
func (c *ShareController) AccessShare(ctx *gin.Context) {
	shareToken := ctx.Param("token")
	extractionCode := ctx.Query("code")
	clientIP := ctx.ClientIP()

	// 暴力破解防护：检查是否被锁定
	if c.bruteProtector.IsLocked(shareToken, clientIP) {
		slog.Warn("share access locked due to brute force", "token", shareToken, "ip", clientIP)
		utils.Fail(ctx, 429, "尝试次数过多，请15分钟后再试")
		return
	}

	shareInfo, err := c.shareService.AccessShare(shareToken, extractionCode)
	if err != nil {
		// 提取码错误时记录失败尝试
		if errors.Is(err, application.ErrExtractCodeWrong) {
			if locked := c.bruteProtector.RecordFailed(shareToken, clientIP); locked {
				slog.Warn("share brute force lock triggered", "token", shareToken, "ip", clientIP)
			}
		}
		slog.Info("share access failed", "token", shareToken, "ip", clientIP, "error", err)
		// 仅暴露用户友好的错误，防止内部错误泄露
		if errors.Is(err, application.ErrExtractCodeWrong) || errors.Is(err, application.ErrShareExpired) || errors.Is(err, application.ErrShareNotFound) {
			utils.Fail(ctx, 400, err.Error())
		} else {
			utils.Fail(ctx, 400, "访问分享失败")
		}
		return
	}

	// 成功时重置失败计数
	c.bruteProtector.Reset(shareToken, clientIP)
	slog.Info("share accessed", "token", shareToken, "ip", clientIP, "file", shareInfo.FileName)
	utils.Success(ctx, shareInfo)
}

var userFacingShareErrors = map[string]struct{}{
	"无权访问该目录":   {},
	"无权访问该文件":   {},
	"文件不存在":     {},
	"目录不存在":     {},
	"该分享不是文件夹":  {},
	"请指定要预览的文件": {},
	"请选择要下载的文件": {},
}

func safeShareErrorMessage(err error, fallback string) string {
	if errors.Is(err, application.ErrExtractCodeWrong) ||
		errors.Is(err, application.ErrShareExpired) ||
		errors.Is(err, application.ErrShareNotFound) {
		return err.Error()
	}
	if _, ok := userFacingShareErrors[err.Error()]; ok {
		return err.Error()
	}
	slog.Warn("share request failed with unexpected error", "error", err)
	return fallback
}

// ListSharedFolder 浏览文件夹分享中的子目录（强制校验子树边界）
func (c *ShareController) ListSharedFolder(ctx *gin.Context) {
	shareToken := ctx.Param("token")
	extractionCode := ctx.Query("code")
	folderID := ctx.Query("folderId")
	page, _ := strconv.Atoi(ctx.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(ctx.DefaultQuery("pageSize", "100"))
	clientIP := ctx.ClientIP()

	if c.bruteProtector.IsLocked(shareToken, clientIP) {
		utils.Fail(ctx, 429, "尝试次数过多，请15分钟后再试")
		return
	}
	listing, err := c.shareService.ListSharedFolder(shareToken, extractionCode, folderID, page, pageSize)
	if err != nil {
		if errors.Is(err, application.ErrExtractCodeWrong) {
			c.bruteProtector.RecordFailed(shareToken, clientIP)
		}
		utils.Fail(ctx, 400, safeShareErrorMessage(err, "加载目录失败"))
		return
	}
	c.bruteProtector.Reset(shareToken, clientIP)
	utils.Success(ctx, listing)
}

// PreviewSharedFile 获取文件夹分享内单个文件的临时预览 URL
func (c *ShareController) PreviewSharedFile(ctx *gin.Context) {
	shareToken := ctx.Param("token")
	extractionCode := ctx.Query("code")
	fileID := ctx.Query("fileId")
	clientIP := ctx.ClientIP()

	if c.bruteProtector.IsLocked(shareToken, clientIP) {
		utils.Fail(ctx, 429, "尝试次数过多，请15分钟后再试")
		return
	}
	preview, err := c.shareService.PreviewSharedFile(shareToken, extractionCode, fileID)
	if err != nil {
		if errors.Is(err, application.ErrExtractCodeWrong) {
			c.bruteProtector.RecordFailed(shareToken, clientIP)
		}
		utils.Fail(ctx, 400, safeShareErrorMessage(err, "预览文件失败"))
		return
	}
	c.bruteProtector.Reset(shareToken, clientIP)
	utils.Success(ctx, preview)
}

// DownloadSharedFile 下载分享的文件（文件夹分享需传 fileId）
// 与 AccessShare 使用同一套暴力破解防护：提取码错误 5 次后按 token+IP 锁定 15 分钟
func (c *ShareController) DownloadSharedFile(ctx *gin.Context) {
	shareToken := ctx.Param("token")
	extractionCode := ctx.Query("code")
	fileID := ctx.Query("fileId")
	clientIP := ctx.ClientIP()

	if c.bruteProtector.IsLocked(shareToken, clientIP) {
		slog.Warn("share download locked due to brute force", "token", shareToken, "ip", clientIP)
		utils.Fail(ctx, 429, "尝试次数过多，请15分钟后再试")
		return
	}

	downloadURL, err := c.shareService.DownloadSharedFile(shareToken, extractionCode, fileID)
	if err != nil {
		if errors.Is(err, application.ErrExtractCodeWrong) {
			if locked := c.bruteProtector.RecordFailed(shareToken, clientIP); locked {
				slog.Warn("share download brute force lock triggered", "token", shareToken, "ip", clientIP)
			}
		}
		slog.Error("下载分享文件失败", "error", err)
		utils.Fail(ctx, 400, "下载失败")
		return
	}

	c.bruteProtector.Reset(shareToken, clientIP)
	utils.Success(ctx, downloadURL)
}
