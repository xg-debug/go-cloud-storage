package transport

import (
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	utils "go-cloud-storage/backend/pkg/utils"
	application "go-cloud-storage/backend/services/ai-service/internal/application"
)

type SummaryController struct{ Service *application.SummaryService }

type generateSummaryRequest struct {
	Force bool `json:"force"`
}

func (c *SummaryController) Get(ctx *gin.Context) {
	result, err := c.Service.Get(ctx.Request.Context(), ctx.GetInt("userId"), ctx.Param("fileId"))
	if err != nil {
		switch {
		case errors.Is(err, application.ErrSummaryNotFound):
			utils.Fail(ctx, http.StatusNotFound, "该文件尚未生成 AI 摘要")
		case errors.Is(err, application.ErrFileUnavailable):
			utils.Fail(ctx, http.StatusNotFound, "文件不存在或无权访问")
		default:
			utils.Fail(ctx, http.StatusServiceUnavailable, "AI 摘要暂时不可用")
		}
		return
	}
	utils.Success(ctx, result)
}

func (c *SummaryController) Generate(ctx *gin.Context) {
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 4<<10)
	var request generateSummaryRequest
	if err := ctx.ShouldBindJSON(&request); err != nil && !errors.Is(err, io.EOF) {
		utils.Fail(ctx, http.StatusBadRequest, "摘要参数错误")
		return
	}
	result, err := c.Service.Summarize(ctx.Request.Context(), ctx.GetInt("userId"), ctx.Param("fileId"), request.Force)
	if err != nil {
		switch {
		case errors.Is(err, application.ErrUnsupportedFile):
			utils.Fail(ctx, http.StatusBadRequest, "该文件格式暂不支持 AI 摘要")
		case errors.Is(err, application.ErrFileUnavailable):
			utils.Fail(ctx, http.StatusNotFound, "文件不存在或无权访问")
		case errors.Is(err, application.ErrSummaryNotIndexed):
			utils.Fail(ctx, http.StatusConflict, "请等待该文件完成 AI 索引后再生成摘要")
		case errors.Is(err, application.ErrSummaryUnavailable):
			utils.Fail(ctx, http.StatusServiceUnavailable, "AI 摘要服务未配置")
		default:
			utils.Fail(ctx, http.StatusServiceUnavailable, "AI 摘要生成暂时不可用")
		}
		return
	}
	utils.Success(ctx, result)
}
