package vector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

const (
	payloadUserID      = "user_id"
	payloadFileID      = "file_id"
	payloadFileVersion = "file_version"
	payloadFileName    = "file_name"
	payloadMIMEType    = "mime_type"
	payloadPage        = "page"
	payloadIndex       = "chunk_index"
	payloadHeading     = "heading"
	payloadText        = "text"
	payloadContentHash = "content_hash"
)

type Qdrant struct {
	Endpoint   string
	APIKey     string
	Collection string
	Dimensions int
	HTTP       *http.Client
}

func NewQdrant(endpoint, apiKey, collection string, dimensions int) (*Qdrant, error) {
	u, err := url.Parse(strings.TrimRight(endpoint, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("Qdrant endpoint must be an http(s) URL without credentials or query")
	}
	store := &Qdrant{Endpoint: strings.TrimRight(u.String(), "/"), APIKey: apiKey, Collection: collection, Dimensions: dimensions, HTTP: &http.Client{Timeout: 30 * time.Second}}
	if err = store.validate(); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *Qdrant) EnsureCollection(ctx context.Context) error {
	if err := s.validate(); err != nil {
		return err
	}
	var info struct {
		Result struct {
			Config struct {
				Params struct {
					Vectors struct {
						Size     int    `json:"size"`
						Distance string `json:"distance"`
					} `json:"vectors"`
				} `json:"params"`
			} `json:"config"`
		} `json:"result"`
	}
	status, err := s.do(ctx, http.MethodGet, s.collectionPath(), nil, &info)
	if err != nil {
		return err
	}
	if status == http.StatusOK {
		if info.Result.Config.Params.Vectors.Size != s.Dimensions || !strings.EqualFold(info.Result.Config.Params.Vectors.Distance, "cosine") {
			return fmt.Errorf("Qdrant collection %q has incompatible vector configuration", s.Collection)
		}
		return nil
	}
	if status != http.StatusNotFound {
		return fmt.Errorf("Qdrant collection check returned status %d", status)
	}
	body := map[string]any{"vectors": map[string]any{"size": s.Dimensions, "distance": "Cosine"}}
	if status, err = s.do(ctx, http.MethodPut, s.collectionPath(), body, nil); err != nil || status/100 != 2 {
		return responseError("create Qdrant collection", status, err)
	}
	for field, kind := range map[string]string{payloadUserID: "integer", payloadFileID: "keyword", payloadFileVersion: "integer", payloadMIMEType: "keyword"} {
		status, err = s.do(ctx, http.MethodPut, s.collectionPath()+"/index?wait=true", map[string]any{"field_name": field, "field_schema": kind}, nil)
		if err != nil || status/100 != 2 {
			return responseError("create Qdrant payload index "+field, status, err)
		}
	}
	return nil
}

func (s *Qdrant) Upsert(ctx context.Context, chunks []domain.Chunk, vectors [][]float32) error {
	if err := s.validate(); err != nil {
		return err
	}
	if len(chunks) == 0 || len(chunks) != len(vectors) {
		return errors.New("chunks and embeddings must be non-empty and have equal length")
	}
	points := make([]map[string]any, len(chunks))
	for i, chunk := range chunks {
		if chunk.PointID == "" || len(vectors[i]) != s.Dimensions {
			return fmt.Errorf("invalid vector point at index %d", i)
		}
		points[i] = map[string]any{"id": chunk.PointID, "vector": vectors[i], "payload": payload(chunk)}
	}
	status, err := s.do(ctx, http.MethodPut, s.collectionPath()+"/points?wait=true", map[string]any{"points": points}, nil)
	if err != nil || status/100 != 2 {
		return responseError("upsert Qdrant points", status, err)
	}
	return nil
}

func (s *Qdrant) Search(ctx context.Context, vector []float32, filter ports.SearchFilter, limit int) ([]ports.SearchResult, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	if len(vector) != s.Dimensions || filter.UserID <= 0 {
		return nil, errors.New("invalid search vector or user filter")
	}
	if limit < 1 || limit > 100 {
		return nil, errors.New("search limit must be between 1 and 100")
	}
	must := buildFilterMust(filter)
	body := map[string]any{"query": vector, "filter": map[string]any{"must": must}, "limit": limit, "with_payload": true, "with_vector": false}
	var response struct {
		Result struct {
			Points []struct {
				Score   float32        `json:"score"`
				Payload map[string]any `json:"payload"`
			} `json:"points"`
		} `json:"result"`
	}
	status, err := s.do(ctx, http.MethodPost, s.collectionPath()+"/points/query", body, &response)
	if err != nil || status/100 != 2 {
		return nil, responseError("query Qdrant points", status, err)
	}
	result := make([]ports.SearchResult, 0, len(response.Result.Points))
	for _, point := range response.Result.Points {
		chunk, err := chunkFromPayload(point.Payload)
		if err != nil {
			return nil, err
		}
		result = append(result, ports.SearchResult{Chunk: chunk, Score: point.Score})
	}
	return result, nil
}

func (s *Qdrant) SearchGrouped(ctx context.Context, vector []float32, filter ports.SearchFilter, limit, groupSize int) ([]ports.SearchResult, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	if len(vector) != s.Dimensions || filter.UserID <= 0 {
		return nil, errors.New("invalid search vector or user filter")
	}
	if limit < 1 || limit > 100 || groupSize < 1 || groupSize > 10 {
		return nil, errors.New("invalid grouped search limit or group size")
	}
	body := map[string]any{
		"query":        vector,
		"filter":       map[string]any{"must": buildFilterMust(filter)},
		"group_by":     payloadFileID,
		"limit":        limit,
		"group_size":   groupSize,
		"with_payload": true,
		"with_vector":  false,
	}
	var response struct {
		Result struct {
			Groups []struct {
				Hits []struct {
					Score   float32        `json:"score"`
					Payload map[string]any `json:"payload"`
				} `json:"hits"`
			} `json:"groups"`
		} `json:"result"`
	}
	status, err := s.do(ctx, http.MethodPost, s.collectionPath()+"/points/query/groups", body, &response)
	if err != nil || status/100 != 2 {
		return nil, responseError("query grouped Qdrant points", status, err)
	}
	result := make([]ports.SearchResult, 0, len(response.Result.Groups)*groupSize)
	for _, group := range response.Result.Groups {
		for _, hit := range group.Hits {
			chunk, err := chunkFromPayload(hit.Payload)
			if err != nil {
				return nil, err
			}
			result = append(result, ports.SearchResult{Chunk: chunk, Score: hit.Score})
		}
	}
	return result, nil
}

func buildFilterMust(filter ports.SearchFilter) []map[string]any {
	must := []map[string]any{match(payloadUserID, filter.UserID)}
	if filter.FileID != "" {
		must = append(must, match(payloadFileID, filter.FileID))
	}
	if len(filter.FileIDs) > 0 {
		must = append(must, map[string]any{"key": payloadFileID, "match": map[string]any{"any": filter.FileIDs}})
	}
	if filter.FileVersion > 0 {
		must = append(must, match(payloadFileVersion, filter.FileVersion))
	}
	if len(filter.MIMETypes) > 0 {
		must = append(must, map[string]any{"key": payloadMIMEType, "match": map[string]any{"any": filter.MIMETypes}})
	}
	return must
}

func (s *Qdrant) DeleteFileVersion(ctx context.Context, userID int, fileID string, fileVersion int64) error {
	if err := s.validate(); err != nil {
		return err
	}
	if userID <= 0 || fileID == "" || fileVersion < 1 {
		return errors.New("invalid file vector selector")
	}
	body := map[string]any{"filter": map[string]any{"must": []map[string]any{match(payloadUserID, userID), match(payloadFileID, fileID), match(payloadFileVersion, fileVersion)}}}
	status, err := s.do(ctx, http.MethodPost, s.collectionPath()+"/points/delete?wait=true", body, nil)
	if err != nil || status/100 != 2 {
		return responseError("delete Qdrant points", status, err)
	}
	return nil
}

func (s *Qdrant) ListFileVersionChunks(ctx context.Context, userID int, fileID string, fileVersion int64, limit int) ([]domain.Chunk, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	if userID <= 0 || fileID == "" || fileVersion < 1 {
		return nil, errors.New("invalid file chunk selector")
	}
	if limit < 1 || limit > 128 {
		return nil, errors.New("chunk scroll limit must be between 1 and 128")
	}
	body := map[string]any{
		"filter":       map[string]any{"must": []map[string]any{match(payloadUserID, userID), match(payloadFileID, fileID), match(payloadFileVersion, fileVersion)}},
		"limit":        limit,
		"with_payload": true,
		"with_vector":  false,
	}
	var response struct {
		Result struct {
			Points []struct {
				Payload map[string]any `json:"payload"`
			} `json:"points"`
		} `json:"result"`
	}
	status, err := s.do(ctx, http.MethodPost, s.collectionPath()+"/points/scroll", body, &response)
	if err != nil || status/100 != 2 {
		return nil, responseError("scroll Qdrant points", status, err)
	}
	chunks := make([]domain.Chunk, 0, len(response.Result.Points))
	for _, point := range response.Result.Points {
		chunk, err := chunkFromPayload(point.Payload)
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, chunk)
	}
	sort.Slice(chunks, func(i, j int) bool {
		return chunks[i].Index < chunks[j].Index
	})
	return chunks, nil
}

func (s *Qdrant) do(ctx context.Context, method, path string, input, output any) (int, error) {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.Endpoint+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.APIKey != "" {
		req.Header.Set("api-key", s.APIKey)
	}
	response, err := s.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if output != nil && response.StatusCode/100 == 2 {
		if err = json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(output); err != nil {
			return response.StatusCode, err
		}
	}
	return response.StatusCode, nil
}

func (s *Qdrant) collectionPath() string { return "/collections/" + url.PathEscape(s.Collection) }
func (s *Qdrant) validate() error {
	if s == nil || s.Endpoint == "" || s.Collection == "" || s.Dimensions < 8 || s.HTTP == nil {
		return errors.New("invalid Qdrant configuration")
	}
	return nil
}

func payload(chunk domain.Chunk) map[string]any {
	return map[string]any{payloadUserID: chunk.UserID, payloadFileID: chunk.FileID, payloadFileVersion: chunk.FileVersion, payloadFileName: chunk.FileName, payloadMIMEType: chunk.MIMEType, payloadPage: chunk.Page, payloadIndex: chunk.Index, payloadHeading: chunk.Heading, payloadText: chunk.Text, payloadContentHash: chunk.ContentHash}
}
func match(key string, value any) map[string]any {
	return map[string]any{"key": key, "match": map[string]any{"value": value}}
}

func chunkFromPayload(value map[string]any) (domain.Chunk, error) {
	integer := func(key string) int64 {
		switch v := value[key].(type) {
		case float64:
			return int64(v)
		case int:
			return int64(v)
		case int64:
			return v
		default:
			return 0
		}
	}
	stringValue := func(key string) string { result, _ := value[key].(string); return result }
	chunk := domain.Chunk{UserID: int(integer(payloadUserID)), FileID: stringValue(payloadFileID), FileVersion: integer(payloadFileVersion), FileName: stringValue(payloadFileName), MIMEType: stringValue(payloadMIMEType), Page: int(integer(payloadPage)), Index: int(integer(payloadIndex)), Heading: stringValue(payloadHeading), Text: stringValue(payloadText), ContentHash: stringValue(payloadContentHash)}
	if chunk.UserID <= 0 || chunk.FileID == "" || chunk.FileVersion < 1 || chunk.Text == "" {
		return domain.Chunk{}, errors.New("invalid Qdrant chunk payload")
	}
	return chunk, nil
}

func responseError(operation string, status int, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return fmt.Errorf("%s returned status %d", operation, status)
}

var (
	_ ports.VectorStore        = (*Qdrant)(nil)
	_ ports.GroupedVectorStore = (*Qdrant)(nil)
	_ ports.ChunkReader        = (*Qdrant)(nil)
)
