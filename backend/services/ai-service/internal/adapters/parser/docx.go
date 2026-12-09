package parser

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"os"
	"strings"

	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

// DOCX extracts text and heading structure from OOXML (.docx) files using Go's
// standard library without external dependencies.
type DOCX struct {
	MaxBytes             int64
	MaxUncompressedBytes int64
	MaxChars             int
	OverlapChars         int
}

func (p DOCX) Parse(ctx context.Context, _, _ string, content io.Reader) (*ports.ParsedDocument, error) {
	maxBytes := p.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 100 << 20
	}
	tmp, size, err := writeLimitedTempFile(ctx, content, "cloudbox-ai-*.docx", maxBytes)
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	defer tmp.Close()

	archive, err := zip.NewReader(tmp, size)
	if err != nil {
		return nil, ErrInvalidDocument
	}
	xmlBytes, err := readDocxDocumentXML(ctx, archive, p.MaxUncompressedBytes)
	if err != nil {
		return nil, err
	}
	sections, err := extractDocxSections(ctx, xmlBytes)
	if err != nil {
		return nil, err
	}
	if len(sections) == 0 {
		return nil, ErrEmptyDocument
	}
	return buildParsedDocument(sections, p.MaxChars, p.OverlapChars)
}

func readDocxDocumentXML(ctx context.Context, archive *zip.Reader, maxUncompressed int64) ([]byte, error) {
	if maxUncompressed <= 0 {
		maxUncompressed = 20 << 20
	}
	for _, file := range archive.File {
		if file.Name != "word/document.xml" {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return nil, ErrInvalidDocument
		}
		defer rc.Close()
		return readLimited(ctx, rc, maxUncompressed)
	}
	return nil, ErrInvalidDocument
}

func extractDocxSections(ctx context.Context, xmlBytes []byte) ([]section, error) {
	decoder := xml.NewDecoder(bytes.NewReader(xmlBytes))
	var sections []section
	current := section{}

	flushSection := func() {
		normalized := normalizeText(current.text)
		if normalized != "" {
			sections = append(sections, section{heading: current.heading, text: normalized})
		}
		current.text = ""
	}

	inParagraph := false
	inText := false
	inTableRow := false
	inTableCell := false
	isHeading := false
	var paraBuf strings.Builder
	var cellParts []string

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, ErrInvalidDocument
		}
		switch elem := tok.(type) {
		case xml.StartElement:
			switch elem.Name.Local {
			case "tr":
				inTableRow = true
				cellParts = cellParts[:0]
			case "tc":
				inTableCell = true
			case "p":
				inParagraph = true
				isHeading = false
				paraBuf.Reset()
			case "pStyle":
				if inParagraph {
					for _, attr := range elem.Attr {
						if attr.Name.Local == "val" && isDocxHeadingStyle(attr.Value) {
							isHeading = true
						}
					}
				}
			case "t":
				if inParagraph {
					inText = true
				}
			case "tab":
				if inParagraph {
					paraBuf.WriteByte('\t')
				}
			case "br", "cr":
				if inParagraph {
					paraBuf.WriteByte('\n')
				}
			}
		case xml.CharData:
			if inParagraph && inText {
				paraBuf.Write(elem)
			}
		case xml.EndElement:
			switch elem.Name.Local {
			case "t":
				inText = false
			case "p":
				if inParagraph {
					text := normalizeText(paraBuf.String())
					if text != "" {
						if inTableCell {
							cellParts = append(cellParts, text)
						} else if isHeading {
							flushSection()
							current.heading = text
						} else {
							if current.text != "" {
								current.text += "\n"
							}
							current.text += text
						}
					}
				}
				inParagraph = false
				inText = false
				isHeading = false
			case "tc":
				inTableCell = false
			case "tr":
				if inTableRow && len(cellParts) > 0 {
					rowText := strings.Join(cellParts, " | ")
					if current.text != "" {
						current.text += "\n"
					}
					current.text += rowText
				}
				inTableRow = false
				cellParts = cellParts[:0]
			}
		}
	}
	flushSection()
	return sections, nil
}

func isDocxHeadingStyle(style string) bool {
	lower := strings.ToLower(strings.TrimSpace(style))
	return strings.HasPrefix(lower, "heading") || strings.HasPrefix(lower, "title") || strings.HasPrefix(lower, "标题")
}

var _ ports.Parser = DOCX{}
