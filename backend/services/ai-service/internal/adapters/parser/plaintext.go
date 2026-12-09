package parser

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

var (
	ErrParserUnavailable = ports.ErrParserUnavailable
	ErrDocumentTooLarge  = ports.ErrDocumentTooLarge
	ErrInvalidText       = ports.ErrInvalidDocument
	ErrInvalidDocument   = ports.ErrInvalidDocument
	ErrEmptyDocument     = ports.ErrEmptyDocument
)

type PlainText struct {
	MaxBytes     int64
	MaxChars     int
	OverlapChars int
}

type section struct {
	page    int
	heading string
	text    string
}

func (p PlainText) Parse(ctx context.Context, name, mimeType string, content io.Reader) (*ports.ParsedDocument, error) {
	maxBytes := p.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 10 << 20
	}
	data, err := readLimited(ctx, content, maxBytes)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(data) || strings.IndexByte(string(data), 0) >= 0 {
		return nil, ErrInvalidText
	}
	text := normalizeText(string(data))
	if text == "" {
		return nil, ErrEmptyDocument
	}
	sections := []section{{text: text}}
	if mimeType == "text/markdown" || strings.HasSuffix(strings.ToLower(name), ".md") || strings.HasSuffix(strings.ToLower(name), ".markdown") {
		sections = markdownSections(text)
	}
	return buildParsedDocument(sections, p.MaxChars, p.OverlapChars)
}

func readLimited(ctx context.Context, content io.Reader, maxBytes int64) ([]byte, error) {
	if content == nil {
		return nil, ErrInvalidDocument
	}
	data, err := io.ReadAll(io.LimitReader(&contextReader{ctx: ctx, reader: content}, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrDocumentTooLarge
	}
	return data, nil
}

func writeLimitedTempFile(ctx context.Context, content io.Reader, pattern string, maxBytes int64) (*os.File, int64, error) {
	if content == nil {
		return nil, 0, ErrInvalidDocument
	}
	tmp, err := os.CreateTemp("", pattern)
	if err != nil {
		return nil, 0, err
	}
	tmpPath := tmp.Name()
	written, err := io.Copy(tmp, io.LimitReader(&contextReader{ctx: ctx, reader: content}, maxBytes+1))
	if err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, 0, err
	}
	if written > maxBytes {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, 0, ErrDocumentTooLarge
	}
	return tmp, written, nil
}

func buildParsedDocument(sections []section, maxChars, overlap int) (*ports.ParsedDocument, error) {
	if maxChars <= 0 {
		maxChars = 600
	}
	if overlap < 0 {
		overlap = 0
	}
	if overlap == 0 {
		if maxChars > 100 {
			overlap = 100
		} else {
			overlap = max(maxChars/5, 1)
		}
	}
	if overlap >= maxChars {
		return nil, errors.New("chunk overlap must be smaller than chunk size")
	}
	result := &ports.ParsedDocument{}
	for _, part := range sections {
		for _, value := range splitRunes(part.text, maxChars, overlap) {
			hash := sha256.Sum256([]byte(value))
			result.Chunks = append(result.Chunks, domain.Chunk{
				Page:        part.page,
				Index:       len(result.Chunks),
				Heading:     part.heading,
				Text:        value,
				ContentHash: fmt.Sprintf("%x", hash),
			})
		}
	}
	if len(result.Chunks) == 0 {
		return nil, ErrEmptyDocument
	}
	return result, nil
}

func normalizeText(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	var lines []string
	scanner := bufio.NewScanner(strings.NewReader(value))
	buf := make([]byte, 64*1024)
	scanner.Buffer(buf, 2<<20)
	blank := false
	for scanner.Scan() {
		line := strings.TrimRightFunc(scanner.Text(), unicode.IsSpace)
		if strings.TrimSpace(line) == "" {
			if !blank && len(lines) > 0 {
				lines = append(lines, "")
			}
			blank = true
			continue
		}
		lines = append(lines, line)
		blank = false
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func markdownSections(value string) []section {
	var result []section
	current := section{}
	flush := func() {
		current.text = strings.TrimSpace(current.text)
		if current.text != "" {
			result = append(result, current)
		}
		current.text = ""
	}
	var fenceChar byte
	fenceCount := 0
	for _, line := range strings.Split(value, "\n") {
		trimmed := strings.TrimSpace(line)
		if fenceCount > 0 {
			if isClosingFence(trimmed, fenceChar, fenceCount) {
				fenceChar = 0
				fenceCount = 0
			}
			if current.text != "" {
				current.text += "\n"
			}
			current.text += line
			continue
		}
		if ch, count, ok := openingFence(trimmed); ok {
			fenceChar = ch
			fenceCount = count
			if current.text != "" {
				current.text += "\n"
			}
			current.text += line
			continue
		}
		if heading, ok := parseATXHeading(trimmed); ok {
			flush()
			current.heading = heading
			continue
		}
		if current.text != "" {
			current.text += "\n"
		}
		current.text += line
	}
	flush()
	if len(result) == 0 {
		return []section{{text: value}}
	}
	return result
}

func openingFence(trimmed string) (byte, int, bool) {
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, false
	}
	ch := trimmed[0]
	count := 0
	for count < len(trimmed) && trimmed[count] == ch {
		count++
	}
	if count < 3 {
		return 0, 0, false
	}
	if ch == '`' && strings.IndexByte(trimmed[count:], '`') >= 0 {
		return 0, 0, false
	}
	return ch, count, true
}

func isClosingFence(trimmed string, ch byte, minCount int) bool {
	if len(trimmed) < minCount || trimmed[0] != ch {
		return false
	}
	count := 0
	for count < len(trimmed) && trimmed[count] == ch {
		count++
	}
	return count >= minCount && strings.TrimSpace(trimmed[count:]) == ""
}

func parseATXHeading(trimmed string) (string, bool) {
	if !strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	hashes := 0
	for hashes < len(trimmed) && trimmed[hashes] == '#' {
		hashes++
	}
	if hashes < 1 || hashes > 6 || hashes >= len(trimmed) {
		return "", false
	}
	if trimmed[hashes] != ' ' && trimmed[hashes] != '\t' {
		return "", false
	}
	heading := strings.TrimSpace(trimmed[hashes+1:])
	if heading == "" {
		return "", false
	}
	return heading, true
}

func splitRunes(value string, maxChars, overlap int) []string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) == 0 {
		return nil
	}
	var result []string
	for start := 0; start < len(runes); {
		end := min(start+maxChars, len(runes))
		if end < len(runes) {
			minBoundary := start + maxChars*3/5
			end = bestSplitBoundary(runes, minBoundary, end)
		}
		chunk := strings.TrimSpace(string(runes[start:end]))
		if chunk != "" {
			result = append(result, chunk)
		}
		if end == len(runes) {
			break
		}
		next := end - overlap
		if next <= start {
			next = end
		}
		start = next
	}
	return result
}

func bestSplitBoundary(runes []rune, minBoundary, end int) int {
	for i := end; i > minBoundary; i-- {
		if runes[i-1] == '\n' {
			return i
		}
	}
	for i := end; i > minBoundary; i-- {
		if isSentenceEnd(runes, i-1) {
			return i
		}
	}
	for i := end; i > minBoundary; i-- {
		if isClauseOrSpace(runes[i-1]) {
			return i
		}
	}
	return end
}

func isSentenceEnd(runes []rune, idx int) bool {
	switch runes[idx] {
	case '。', '！', '？', '；', '!', '?', ';':
		return true
	case '.':
		if idx+1 < len(runes) && (unicode.IsLetter(runes[idx+1]) || unicode.IsDigit(runes[idx+1])) {
			return false
		}
		return true
	default:
		return false
	}
}

func isClauseOrSpace(r rune) bool {
	switch r {
	case '，', '、', ',':
		return true
	default:
		return unicode.IsSpace(r)
	}
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(data []byte) (int, error) {
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	default:
		return r.reader.Read(data)
	}
}

var _ ports.Parser = PlainText{}
