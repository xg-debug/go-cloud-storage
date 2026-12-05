package parser

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestMarkdownPreservesHeadingsAndStableChunkOrder(t *testing.T) {
	input := "# 上传流程\n第一段内容。\n\n第二段内容。\n## 重试\n失败后重试。"
	document, err := (PlainText{MaxChars: 20, OverlapChars: 4}).Parse(context.Background(), "design.md", "text/markdown", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(document.Chunks))
	}
	if document.Chunks[0].Heading != "上传流程" || document.Chunks[len(document.Chunks)-1].Heading != "重试" {
		t.Fatalf("headings not preserved: %+v", document.Chunks)
	}
	for index, chunk := range document.Chunks {
		if chunk.Index != index || chunk.Text == "" || chunk.ContentHash == "" {
			t.Fatalf("invalid chunk %d: %+v", index, chunk)
		}
	}
}

func TestPlainTextRejectsOversizeBinaryAndEmptyInput(t *testing.T) {
	parser := PlainText{MaxBytes: 4}
	if _, err := parser.Parse(context.Background(), "a.txt", "text/plain", strings.NewReader("12345")); !errors.Is(err, ErrDocumentTooLarge) {
		t.Fatalf("oversize error = %v", err)
	}
	if _, err := (PlainText{}).Parse(context.Background(), "a.txt", "text/plain", strings.NewReader("a\x00b")); !errors.Is(err, ErrInvalidText) {
		t.Fatalf("binary error = %v", err)
	}
	if _, err := (PlainText{}).Parse(context.Background(), "a.txt", "text/plain", strings.NewReader("  \n")); !errors.Is(err, ErrEmptyDocument) {
		t.Fatalf("empty error = %v", err)
	}
}

func TestPlainTextHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (PlainText{}).Parse(ctx, "a.txt", "text/plain", strings.NewReader("text")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
}
