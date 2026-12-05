package application

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

var ErrInvalidSearch = errors.New("invalid AI search request")

type SearchService struct {
	Embedder ports.Embedder
	Vectors  ports.VectorStore
	Files    FileReader
}

func (s *SearchService) Search(ctx context.Context, userID int, query string, limit int, mimeTypes []string) ([]ports.SearchResult, error) {
	query = strings.TrimSpace(query)
	if userID <= 0 || query == "" || utf8.RuneCountInString(query) > 500 || limit < 1 || limit > 20 || len(mimeTypes) > 2 || s == nil || s.Embedder == nil || s.Vectors == nil || s.Files == nil {
		return nil, ErrInvalidSearch
	}
	for _, mimeType := range mimeTypes {
		if mimeType != "text/plain" && mimeType != "text/markdown" {
			return nil, ErrInvalidSearch
		}
	}
	vectors, err := s.Embedder.Embed(ctx, []string{query})
	if err != nil {
		return nil, err
	}
	if len(vectors) != 1 {
		return nil, errors.New("embedding provider returned no query vector")
	}
	results, err := s.Vectors.Search(ctx, vectors[0], ports.SearchFilter{UserID: userID, MIMETypes: mimeTypes}, limit)
	if err != nil {
		return nil, err
	}
	type versionKey struct {
		fileID  string
		version int64
	}
	files := make(map[versionKey]bool, len(results))
	verified := make([]ports.SearchResult, 0, len(results))
	for _, result := range results {
		key := versionKey{fileID: result.Chunk.FileID, version: result.Chunk.FileVersion}
		valid, exists := files[key]
		if !exists {
			file, lookupErr := s.Files.Get(ctx, userID, result.Chunk.FileID)
			if errors.Is(lookupErr, ports.ErrFileNotFound) {
				files[key] = false
				continue
			}
			if lookupErr != nil {
				return nil, lookupErr
			}
			valid = sameFileVersion(userID, result.Chunk.FileID, result.Chunk.FileVersion, "", file)
			files[key] = valid
		}
		if valid {
			verified = append(verified, result)
		}
	}
	return verified, nil
}
