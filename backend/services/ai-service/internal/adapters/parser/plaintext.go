package parser

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

var (
	ErrDocumentTooLarge = errors.New("document text exceeds parser limit")
	ErrInvalidText      = errors.New("document is not valid UTF-8 text")
	ErrEmptyDocument    = errors.New("document contains no indexable text")
)

type PlainText struct {
	MaxBytes     int64
	MaxChars     int
	OverlapChars int
}

type section struct {
	heading string
	text    string
}

func (p PlainText) Parse(ctx context.Context, name, mimeType string, content io.Reader) (*ports.ParsedDocument, error) {
	maxBytes := p.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 10 << 20
	}
	data, err := io.ReadAll(io.LimitReader(&contextReader{ctx: ctx, reader: content}, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrDocumentTooLarge
	}
	if !utf8.Valid(data) || strings.IndexByte(string(data), 0) >= 0 {
		return nil, ErrInvalidText
	}
	text := normalizeText(string(data))
	if text == "" {
		return nil, ErrEmptyDocument
	}
	maxChars := p.MaxChars
	if maxChars <= 0 {
		maxChars = 2400
	}
	overlap := p.OverlapChars
	if overlap < 0 {
		overlap = 0
	}
	if overlap == 0 {
		overlap = 300
	}
	if overlap >= maxChars {
		return nil, errors.New("chunk overlap must be smaller than chunk size")
	}
	sections := []section{{text: text}}
	if mimeType == "text/markdown" || strings.HasSuffix(strings.ToLower(name), ".md") || strings.HasSuffix(strings.ToLower(name), ".markdown") {
		sections = markdownSections(text)
	}
	result := &ports.ParsedDocument{}
	for _, part := range sections {
		for _, value := range splitRunes(part.text, maxChars, overlap) {
			hash := sha256.Sum256([]byte(value))
			result.Chunks = append(result.Chunks, domain.Chunk{
				Index: len(result.Chunks), Heading: part.heading, Text: value,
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
	for _, line := range strings.Split(value, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			heading := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			if heading != "" {
				flush()
				current.heading = heading
				continue
			}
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
			for i := end; i > minBoundary; i-- {
				if unicode.IsSpace(runes[i-1]) {
					end = i
					break
				}
			}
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
