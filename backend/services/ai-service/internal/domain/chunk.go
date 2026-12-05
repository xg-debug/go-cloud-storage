package domain

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
)

var chunkPointNamespace = uuid.MustParse("db8c77f5-b047-5a94-a0a2-f2c0e2b73772")

type Chunk struct {
	PointID     string
	UserID      int
	FileID      string
	FileVersion int64
	FileName    string
	MIMEType    string
	Page        int
	Index       int
	Heading     string
	Text        string
	ContentHash string
}

func ChunkPointID(fileID string, fileVersion int64, chunkIndex int) (string, error) {
	if fileID == "" {
		return "", errors.New("file ID is required")
	}
	if fileVersion < 1 {
		return "", errors.New("file version must be positive")
	}
	if chunkIndex < 0 {
		return "", errors.New("chunk index must not be negative")
	}
	name := fmt.Sprintf("%d:%s\x00%d\x00%d", len(fileID), fileID, fileVersion, chunkIndex)
	return uuid.NewSHA1(chunkPointNamespace, []byte(name)).String(), nil
}
