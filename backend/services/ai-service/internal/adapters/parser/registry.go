package parser

import (
	"context"
	"io"

	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

// Registry dispatches document parsing by canonical MIME type.
type Registry struct {
	PlainText ports.Parser
	PDF       ports.Parser
	DOCX      ports.Parser
}

func NewRegistry() *Registry {
	return &Registry{
		PlainText: PlainText{},
		PDF:       PDF{},
		DOCX:      DOCX{},
	}
}

func (r *Registry) Parse(ctx context.Context, name, mimeType string, content io.Reader) (*ports.ParsedDocument, error) {
	if r == nil {
		return nil, ErrParserUnavailable
	}
	switch mimeType {
	case "text/plain", "text/markdown":
		if r.PlainText == nil {
			return nil, ErrParserUnavailable
		}
		return r.PlainText.Parse(ctx, name, mimeType, content)
	case "application/pdf":
		if r.PDF == nil {
			return nil, ErrParserUnavailable
		}
		return r.PDF.Parse(ctx, name, mimeType, content)
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		if r.DOCX == nil {
			return nil, ErrParserUnavailable
		}
		return r.DOCX.Parse(ctx, name, mimeType, content)
	default:
		return nil, ErrParserUnavailable
	}
}

var _ ports.Parser = (*Registry)(nil)
