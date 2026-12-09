package application

import (
	"context"
	"errors"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	contracts "go-cloud-storage/backend/pkg/contracts"
	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

var ErrInvalidSearch = errors.New("invalid AI search request")

type FolderFileLister interface {
	ListSubtreeFileIDs(ctx context.Context, userID int, folderID string, extensions []string, limit int) ([]string, error)
}

type SearchOptions struct {
	MIMETypes  []string
	Extensions []string
	FolderID   string
}

type SearchService struct {
	Embedder    ports.Embedder
	Vectors     ports.VectorStore
	Files       FileReader
	FolderFiles FolderFileLister
	MinScore    float32
}

func (s *SearchService) Search(ctx context.Context, userID int, query string, limit int, mimeTypes []string) ([]ports.SearchResult, error) {
	return s.SearchWithOptions(ctx, userID, query, limit, SearchOptions{MIMETypes: mimeTypes})
}

func (s *SearchService) SearchWithOptions(ctx context.Context, userID int, query string, limit int, opts SearchOptions) ([]ports.SearchResult, error) {
	query = strings.TrimSpace(query)
	folderID := strings.TrimSpace(opts.FolderID)
	if userID <= 0 || query == "" || utf8.RuneCountInString(query) > 500 || limit < 1 || limit > 20 || len(opts.MIMETypes) > 4 || len(opts.Extensions) > 10 || len(folderID) > 64 || s == nil || s.Embedder == nil || s.Vectors == nil || s.Files == nil {
		return nil, ErrInvalidSearch
	}
	effectiveMIMEs, emptyScope, err := resolveSearchMIMETypes(opts.MIMETypes, opts.Extensions)
	if err != nil {
		return nil, err
	}
	if emptyScope {
		return []ports.SearchResult{}, nil
	}

	var allowedFileIDs map[string]struct{}
	var filterFileIDs []string
	if folderID != "" {
		lister := s.FolderFiles
		if lister == nil {
			lister, _ = s.Files.(FolderFileLister)
		}
		if lister == nil {
			return nil, errors.New("folder scope lookup unavailable")
		}
		filterExtensions := extensionsForMIMETypes(effectiveMIMEs)
		fileIDs, listErr := lister.ListSubtreeFileIDs(ctx, userID, folderID, filterExtensions, 2000)
		if listErr != nil {
			return nil, listErr
		}
		if len(fileIDs) == 0 {
			return []ports.SearchResult{}, nil
		}
		allowedFileIDs = make(map[string]struct{}, len(fileIDs))
		filterFileIDs = make([]string, 0, len(fileIDs))
		for _, id := range fileIDs {
			trimmed := strings.TrimSpace(id)
			if trimmed == "" {
				continue
			}
			if _, seen := allowedFileIDs[trimmed]; seen {
				continue
			}
			allowedFileIDs[trimmed] = struct{}{}
			filterFileIDs = append(filterFileIDs, trimmed)
		}
		if len(filterFileIDs) == 0 {
			return []ports.SearchResult{}, nil
		}
	}

	vectors, err := s.Embedder.Embed(ctx, []string{query})
	if err != nil {
		return nil, err
	}
	if len(vectors) != 1 {
		return nil, errors.New("embedding provider returned no query vector")
	}

	filter := ports.SearchFilter{UserID: userID, FileIDs: filterFileIDs, MIMETypes: effectiveMIMEs}
	var results []ports.SearchResult
	if grouped, ok := s.Vectors.(ports.GroupedVectorStore); ok {
		groupLimit := min(max(limit*2, 20), 50)
		results, err = grouped.SearchGrouped(ctx, vectors[0], filter, groupLimit, 6)
	} else {
		fetchLimit := min(max(limit*4, 40), 100)
		results, err = s.Vectors.Search(ctx, vectors[0], filter, fetchLimit)
	}
	if err != nil {
		return nil, err
	}

	allowedMIMEs := make(map[string]struct{}, len(effectiveMIMEs))
	for _, m := range effectiveMIMEs {
		allowedMIMEs[m] = struct{}{}
	}

	type versionKey struct {
		fileID  string
		version int64
	}
	type fileGroup struct {
		chunk    domain.Chunk
		snippets []ports.SearchSnippet
	}
	files := make(map[versionKey]*contracts.FileMetadata, len(results))
	groups := make(map[string]*fileGroup, min(limit, len(results)))
	order := make([]string, 0, min(limit, len(results)))

	for _, result := range results {
		if len(allowedFileIDs) > 0 {
			if _, ok := allowedFileIDs[result.Chunk.FileID]; !ok {
				continue
			}
		}
		key := versionKey{fileID: result.Chunk.FileID, version: result.Chunk.FileVersion}
		file, cached := files[key]
		if !cached {
			lookedUp, lookupErr := s.Files.Get(ctx, userID, result.Chunk.FileID)
			if errors.Is(lookupErr, ports.ErrFileNotFound) {
				files[key] = nil
				continue
			}
			if lookupErr != nil {
				return nil, lookupErr
			}
			if !sameFileVersion(userID, result.Chunk.FileID, result.Chunk.FileVersion, "", lookedUp) {
				files[key] = nil
				continue
			}
			file = lookedUp
			files[key] = file
		}
		if file == nil {
			continue
		}
		result.Chunk.FileName = file.Name
		if result.Chunk.MIMEType == "" {
			if mimeType, ok := SupportedMIME(file.Name, file.FileExtension); ok {
				result.Chunk.MIMEType = mimeType
			}
		}
		if len(allowedMIMEs) > 0 {
			if _, ok := allowedMIMEs[result.Chunk.MIMEType]; !ok {
				continue
			}
		}

		score := rerankSearchScore(query, result.Chunk, result.Score)
		if s.MinScore > 0 && score < s.MinScore {
			continue
		}
		snippet := ports.SearchSnippet{
			Score:   score,
			Page:    result.Chunk.Page,
			Heading: result.Chunk.Heading,
			Text:    result.Chunk.Text,
			Index:   result.Chunk.Index,
		}
		grp, exists := groups[result.Chunk.FileID]
		if !exists {
			grp = &fileGroup{chunk: result.Chunk}
			groups[result.Chunk.FileID] = grp
			order = append(order, result.Chunk.FileID)
		}
		grp.snippets = append(grp.snippets, snippet)
	}

	aggregated := make([]ports.SearchResult, 0, len(order))
	for _, fileID := range order {
		grp := groups[fileID]
		sort.SliceStable(grp.snippets, func(i, j int) bool {
			if grp.snippets[i].Score != grp.snippets[j].Score {
				return grp.snippets[i].Score > grp.snippets[j].Score
			}
			return grp.snippets[i].Index < grp.snippets[j].Index
		})
		if len(grp.snippets) > 3 {
			grp.snippets = grp.snippets[:3]
		}
		best := grp.snippets[0]
		leadChunk := grp.chunk
		leadChunk.Page = best.Page
		leadChunk.Heading = best.Heading
		leadChunk.Text = best.Text
		leadChunk.Index = best.Index
		aggregated = append(aggregated, ports.SearchResult{
			Chunk:      leadChunk,
			Score:      best.Score,
			MatchCount: len(grp.snippets),
			Matches:    grp.snippets,
		})
	}

	sort.SliceStable(aggregated, func(i, j int) bool {
		return aggregated[i].Score > aggregated[j].Score
	})

	if s.MinScore > 0 && len(aggregated) > 1 {
		topScore := aggregated[0].Score
		filtered := aggregated[:1]
		for _, item := range aggregated[1:] {
			if item.Score < topScore-0.22 && item.Score < 0.52 {
				continue
			}
			filtered = append(filtered, item)
		}
		aggregated = filtered
	}
	if len(aggregated) > limit {
		aggregated = aggregated[:limit]
	}
	return aggregated, nil
}

func rerankSearchScore(query string, chunk domain.Chunk, semanticScore float32) float32 {
	score := semanticScore
	target := strings.ToLower(strings.TrimSpace(chunk.Heading + " " + chunk.Text))
	terms, phrases := extractSearchTerms(query)
	if len(terms) > 0 {
		matched := 0
		for _, term := range terms {
			if strings.Contains(target, term) {
				matched++
			}
		}
		lexicalBoost := (float32(matched) / float32(len(terms))) * 0.10
		for _, phrase := range phrases {
			if utf8.RuneCountInString(phrase) >= 4 && strings.Contains(target, phrase) {
				lexicalBoost += 0.03
				break
			}
		}
		if lexicalBoost > 0.12 {
			lexicalBoost = 0.12
		}
		score += lexicalBoost
	}

	if hanRatio(query) >= 0.35 && hanRatio(chunk.Text) < 0.08 {
		score -= 0.10
	}
	if score < 0 {
		return 0
	}
	if score > 1 {
		return 1
	}
	return score
}

func extractSearchTerms(query string) ([]string, []string) {
	lower := strings.ToLower(strings.TrimSpace(query))
	seen := map[string]struct{}{}
	var terms []string
	var phrases []string
	addTerm := func(term string) {
		if term == "" {
			return
		}
		if _, ok := seen[term]; ok {
			return
		}
		seen[term] = struct{}{}
		terms = append(terms, term)
	}

	var asciiBuf []rune
	var hanBuf []rune
	flushASCII := func() {
		if len(asciiBuf) >= 2 {
			addTerm(string(asciiBuf))
		}
		asciiBuf = asciiBuf[:0]
	}
	flushHan := func() {
		if len(hanBuf) == 0 {
			return
		}
		if len(hanBuf) >= 4 {
			phrases = append(phrases, string(hanBuf))
		}
		if len(hanBuf) == 1 {
			addTerm(string(hanBuf))
		} else {
			for i := 0; i < len(hanBuf)-1; i++ {
				addTerm(string(hanBuf[i : i+2]))
			}
			if len(hanBuf) <= 6 {
				addTerm(string(hanBuf))
			}
		}
		hanBuf = hanBuf[:0]
	}

	for _, r := range lower {
		switch {
		case unicode.Is(unicode.Han, r):
			flushASCII()
			hanBuf = append(hanBuf, r)
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			flushHan()
			asciiBuf = append(asciiBuf, r)
		default:
			flushASCII()
			flushHan()
		}
	}
	flushASCII()
	flushHan()
	return terms, phrases
}

func hanRatio(text string) float32 {
	var hanCount, totalCount int
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			hanCount++
			totalCount++
		} else if unicode.IsLetter(r) {
			totalCount++
		}
	}
	if totalCount == 0 {
		return 0
	}
	return float32(hanCount) / float32(totalCount)
}

func resolveSearchMIMETypes(mimeTypes, extensions []string) ([]string, bool, error) {
	var normalizedMIMEs []string
	if len(mimeTypes) > 0 {
		seen := make(map[string]struct{}, len(mimeTypes))
		normalizedMIMEs = make([]string, 0, len(mimeTypes))
		for _, mimeType := range mimeTypes {
			if !IsSupportedMIME(mimeType) {
				return nil, false, ErrInvalidSearch
			}
			if _, ok := seen[mimeType]; ok {
				continue
			}
			seen[mimeType] = struct{}{}
			normalizedMIMEs = append(normalizedMIMEs, mimeType)
		}
	}

	var extMIMEs []string
	if len(extensions) > 0 {
		seen := make(map[string]struct{}, len(extensions))
		extMIMEs = make([]string, 0, len(extensions))
		for _, rawExt := range extensions {
			ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(rawExt), "."))
			if ext == "" {
				return nil, false, ErrInvalidSearch
			}
			mimeType, ok := SupportedMIME("", ext)
			if !ok {
				return nil, false, ErrInvalidSearch
			}
			if _, exists := seen[mimeType]; exists {
				continue
			}
			seen[mimeType] = struct{}{}
			extMIMEs = append(extMIMEs, mimeType)
		}
	}

	if len(normalizedMIMEs) == 0 {
		return extMIMEs, false, nil
	}
	if len(extMIMEs) == 0 {
		return normalizedMIMEs, false, nil
	}
	extSet := make(map[string]struct{}, len(extMIMEs))
	for _, m := range extMIMEs {
		extSet[m] = struct{}{}
	}
	intersection := make([]string, 0, min(len(normalizedMIMEs), len(extMIMEs)))
	for _, m := range normalizedMIMEs {
		if _, ok := extSet[m]; ok {
			intersection = append(intersection, m)
		}
	}
	if len(intersection) == 0 {
		return nil, true, nil
	}
	return intersection, false, nil
}

func extensionsForMIMETypes(mimeTypes []string) []string {
	if len(mimeTypes) == 0 {
		return SupportedExtensions()
	}
	var out []string
	seen := make(map[string]struct{}, len(mimeTypes)*2)
	appendExt := func(exts ...string) {
		for _, ext := range exts {
			if _, ok := seen[ext]; ok {
				continue
			}
			seen[ext] = struct{}{}
			out = append(out, ext)
		}
	}
	for _, mimeType := range mimeTypes {
		switch mimeType {
		case MIMETextPlain:
			appendExt("txt")
		case MIMETextMarkdown:
			appendExt("md", "markdown")
		case MIMEPDF:
			appendExt("pdf")
		case MIMEDOCX:
			appendExt("docx")
		}
	}
	return out
}
