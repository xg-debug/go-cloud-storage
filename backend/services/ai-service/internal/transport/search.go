package transport

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	utils "go-cloud-storage/backend/pkg/utils"
	application "go-cloud-storage/backend/services/ai-service/internal/application"
)

type SearchController struct{ Service *application.SearchService }

type searchRequest struct {
	Query     string   `json:"query"`
	Limit     int      `json:"limit"`
	MIMETypes []string `json:"mimeTypes"`
}

func (c *SearchController) Search(ctx *gin.Context) {
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 16<<10)
	var request searchRequest
	if err := ctx.ShouldBindJSON(&request); err != nil {
		utils.Fail(ctx, http.StatusBadRequest, "搜索参数错误")
		return
	}
	if request.Limit == 0 {
		request.Limit = 10
	}
	results, err := c.Service.Search(ctx.Request.Context(), ctx.GetInt("userId"), request.Query, request.Limit, request.MIMETypes)
	if err != nil {
		if errors.Is(err, application.ErrInvalidSearch) {
			utils.Fail(ctx, http.StatusBadRequest, "请输入 1 至 500 个字符的搜索内容")
			return
		}
		utils.Fail(ctx, http.StatusServiceUnavailable, "AI 搜索暂时不可用")
		return
	}
	items := make([]gin.H, 0, len(results))
	for _, result := range results {
		items = append(items, gin.H{"fileId": result.Chunk.FileID, "fileName": result.Chunk.FileName, "version": result.Chunk.FileVersion, "score": result.Score, "page": result.Chunk.Page, "heading": result.Chunk.Heading, "text": result.Chunk.Text})
	}
	utils.Success(ctx, gin.H{"items": items, "total": len(items)})
}
