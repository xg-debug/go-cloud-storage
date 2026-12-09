package transport

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	utils "go-cloud-storage/backend/pkg/utils"
	repository "go-cloud-storage/backend/services/ai-service/internal/adapters/repository"
	application "go-cloud-storage/backend/services/ai-service/internal/application"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

type DocumentController struct{ Service *application.DocumentService }

func (c *DocumentController) Status(ctx *gin.Context) {
	document, err := c.Service.Status(ctx.Request.Context(), ctx.GetInt("userId"), ctx.Param("fileId"))
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) || errors.Is(err, application.ErrDocumentNotFound) {
			utils.Fail(ctx, http.StatusNotFound, "该文件尚未建立 AI 索引")
			return
		}
		utils.Fail(ctx, http.StatusServiceUnavailable, "AI 索引状态暂时不可用")
		return
	}
	utils.Success(ctx, gin.H{
		"fileId":    document.FileID,
		"version":   document.FileVersion,
		"status":    document.Status,
		"errorCode": document.LastErrorCode,
		"updatedAt": document.UpdatedAt,
		"retryable": document.Status == "failed" && application.IsRetryableErrorCode(document.LastErrorCode),
	})
}

func (c *DocumentController) Reindex(ctx *gin.Context) {
	document, err := c.Service.Reindex(ctx.Request.Context(), ctx.GetInt("userId"), ctx.Param("fileId"))
	if err != nil {
		switch {
		case errors.Is(err, application.ErrUnsupportedFile):
			utils.Fail(ctx, http.StatusBadRequest, "该文件格式暂不支持 AI 索引")
		case errors.Is(err, application.ErrFileUnavailable):
			utils.Fail(ctx, http.StatusNotFound, "文件不存在或无权访问")
		case errors.Is(err, ports.ErrIndexBusy):
			utils.Fail(ctx, http.StatusConflict, "该文件正在建立索引")
		default:
			utils.Fail(ctx, http.StatusServiceUnavailable, "AI 索引任务暂时无法创建")
		}
		return
	}
	utils.Success(ctx, gin.H{"fileId": document.FileID, "version": document.FileVersion, "status": document.Status})
}

func (c *DocumentController) Backfill(ctx *gin.Context) {
	summary, err := c.Service.Backfill(ctx.Request.Context(), ctx.GetInt("userId"))
	if err != nil {
		utils.Fail(ctx, http.StatusServiceUnavailable, "历史文件索引任务暂时无法创建")
		return
	}
	utils.Success(ctx, summary)
}
