package application

import domain "go-cloud-storage/backend/internal/modules/file/domain"

const (
	ConflictFail   = "fail"
	ConflictRename = "rename"
	ConflictSkip   = "skip"
)

// InitChunkUploadInput is the application-layer command for starting or resuming
// a multipart upload. HTTP/Gin request binding should be converted to this type
// by the controller instead of leaking gin.Context/gin.H into service APIs.
type InitChunkUploadInput struct {
	UserID           int
	FileName         string
	FileHash         string
	ParentID         string
	FileSize         int64
	ChunkSize        int64
	TotalChunks      int
	ConflictStrategy string
}

// InitChunkUploadResult is transport-neutral and can be returned by HTTP today
// and by gRPC later without changing the core upload logic.
type InitChunkUploadResult struct {
	Finished       bool         `json:"finished"`
	Skipped        bool         `json:"skipped,omitempty"`
	FileName       string       `json:"fileName,omitempty"`
	File           *domain.File `json:"file,omitempty"`
	URL            string       `json:"url,omitempty"`
	FileHash       string       `json:"fileHash,omitempty"`
	UploadID       string       `json:"uploadId,omitempty"`
	UploadedChunks []int        `json:"uploadedChunks,omitempty"`
	ChunkSize      int64        `json:"chunkSize,omitempty"`
	TotalChunks    int          `json:"totalChunks,omitempty"`
}

// ChunkUploadProgress is the typed representation of resumable upload state.
type ChunkUploadProgress struct {
	Status         string `json:"status"`
	UploadID       string `json:"uploadId,omitempty"`
	UploadedChunks []int  `json:"uploadedChunks"`
	UploadedCount  int    `json:"uploadedCount,omitempty"`
}

type DirectUploadPart struct {
	URL              string `json:"url"`
	ExpiresInSeconds int64  `json:"expiresInSeconds"`
}
