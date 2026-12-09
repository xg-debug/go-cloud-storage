package parser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

// PDF extracts UTF-8 text per page using Poppler's pdftotext CLI.
type PDF struct {
	Binary       string
	MaxBytes     int64
	MaxTextBytes int64
	MaxPages     int
	MaxChars     int
	OverlapChars int
}

func (p PDF) Parse(ctx context.Context, _, _ string, content io.Reader) (*ports.ParsedDocument, error) {
	binary := strings.TrimSpace(p.Binary)
	if binary == "" {
		binary = "pdftotext"
	}
	if _, err := exec.LookPath(binary); err != nil {
		return nil, ErrParserUnavailable
	}
	maxBytes := p.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 100 << 20
	}
	tmp, _, err := writeLimitedTempFile(ctx, content, "cloudbox-ai-*.pdf", maxBytes)
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	var head [64]byte
	n, readHeadErr := tmp.ReadAt(head[:], 0)
	if closeErr := tmp.Close(); closeErr != nil {
		return nil, closeErr
	}
	if readHeadErr != nil && !errors.Is(readHeadErr, io.EOF) {
		return nil, readHeadErr
	}
	if !hasPDFHeader(head[:n]) {
		return nil, ErrInvalidDocument
	}

	maxPages := p.MaxPages
	if maxPages <= 0 {
		maxPages = 300
	}
	maxTextBytes := p.MaxTextBytes
	if maxTextBytes <= 0 {
		maxTextBytes = 10 << 20
	}
	cmd := exec.CommandContext(ctx, binary, "-raw", "-enc", "UTF-8", "-f", "1", "-l", strconv.Itoa(maxPages), "-q", tmpPath, "-")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr limitedBuffer
	stderr.limit = 8 << 10
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDocument, err)
	}
	textData, readErr := readLimited(ctx, stdout, maxTextBytes)
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if readErr != nil {
		return nil, readErr
	}
	if waitErr != nil {
		return nil, fmt.Errorf("%w: %v (%s)", ErrInvalidDocument, waitErr, strings.TrimSpace(stderr.String()))
	}

	rawPages := strings.Split(string(textData), "\f")
	var sections []section
	for idx, rawPage := range rawPages {
		cleaned := cleanPDFPageText(rawPage)
		if cleaned == "" {
			continue
		}
		sections = append(sections, section{page: idx + 1, text: cleaned})
	}
	if len(sections) == 0 {
		return nil, ErrEmptyDocument
	}
	return buildParsedDocument(sections, p.MaxChars, p.OverlapChars)
}

var (
	rePageNumberLine  = regexp.MustCompile(`^(?:[-—–·]\s*)?\d{1,4}(?:\s*/\s*\d{1,4})?(?:\s*[-—–·])?$`)
	reChinesePageLine = regexp.MustCompile(`^第\s*\d{1,4}\s*页(?:\s*/\s*共\s*\d{1,4}\s*页)?$`)
	reSectionPrefix   = regexp.MustCompile(`^(?:[一二三四五六七八九十]+、|（[一二三四五六七八九十]+）|\([a-zA-Z0-9]+\)|\d+(?:\.\d+)+[\s、]|-\s+|•\s+|\*\s+)`)
	reNumberDotPrefix = regexp.MustCompile(`^\d{1,2}\.\s+`)
)

func cleanPDFPageText(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	var paragraphs []string
	var current string

	flush := func() {
		if current != "" {
			paragraphs = append(paragraphs, current)
			current = ""
		}
	}

	for _, rawLine := range strings.Split(raw, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			flush()
			continue
		}
		if isPageNoiseLine(line) {
			continue
		}
		if current == "" {
			current = line
			continue
		}
		if endsWithSentencePunctuation(current) || startsNewBlock(line) {
			flush()
			current = line
			continue
		}
		current = joinSoftWrappedLine(current, line)
	}
	flush()
	return strings.TrimSpace(strings.Join(paragraphs, "\n\n"))
}

func isPageNoiseLine(line string) bool {
	if utf8.RuneCountInString(line) > 20 {
		return false
	}
	return rePageNumberLine.MatchString(line) || reChinesePageLine.MatchString(line)
}

func endsWithSentencePunctuation(line string) bool {
	r, _ := utf8.DecodeLastRuneInString(line)
	switch r {
	case '。', '！', '？', '；', '：', '.', '!', '?', ':', ';':
		return true
	default:
		return false
	}
}

func startsNewBlock(line string) bool {
	return reSectionPrefix.MatchString(line) || reNumberDotPrefix.MatchString(line)
}

func joinSoftWrappedLine(prev, next string) string {
	if strings.HasSuffix(prev, "-") && len(prev) >= 2 {
		beforeHyphen, _ := utf8.DecodeLastRuneInString(prev[:len(prev)-1])
		firstNext, _ := utf8.DecodeRuneInString(next)
		if isASCIILetter(beforeHyphen) && isASCIILetter(firstNext) {
			return prev[:len(prev)-1] + next
		}
	}
	lastPrev, _ := utf8.DecodeLastRuneInString(prev)
	firstNext, _ := utf8.DecodeRuneInString(next)
	if isASCIIWordChar(lastPrev) && isASCIIWordChar(firstNext) {
		return prev + " " + next
	}
	if unicode.IsPunct(lastPrev) && lastPrev < 128 && isASCIIWordChar(firstNext) {
		return prev + " " + next
	}
	return prev + next
}

func isASCIILetter(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isASCIIWordChar(r rune) bool {
	return isASCIILetter(r) || (r >= '0' && r <= '9')
}

func hasPDFHeader(data []byte) bool {
	trimmed := bytes.TrimLeft(data, " \t\r\n")
	return bytes.HasPrefix(trimmed, []byte("%PDF-"))
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() < b.limit {
		remain := b.limit - b.buf.Len()
		if len(p) > remain {
			_, _ = b.buf.Write(p[:remain])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }

var _ ports.Parser = PDF{}
