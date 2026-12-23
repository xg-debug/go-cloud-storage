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

func TestMarkdownIgnoresHashesInsideFencedCodeBlocksAndTags(t *testing.T) {
	input := "# 部署说明\n```bash\n# 这是注释不是标题\necho hello\n```\n正文包含 #tag 标签。\n~~~python\n# python comment\n~~~\n## 下一步\n继续执行。"
	document, err := (PlainText{MaxChars: 2400, OverlapChars: 300}).Parse(context.Background(), "deploy.md", "text/markdown", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Chunks) != 2 {
		t.Fatalf("expected 2 sections, got %d: %+v", len(document.Chunks), document.Chunks)
	}
	if document.Chunks[0].Heading != "部署说明" || !strings.Contains(document.Chunks[0].Text, "# 这是注释不是标题") || !strings.Contains(document.Chunks[0].Text, "# python comment") {
		t.Fatalf("code block hashes split first section unexpectedly: %+v", document.Chunks[0])
	}
	if document.Chunks[1].Heading != "下一步" {
		t.Fatalf("expected second heading 下一步, got %q", document.Chunks[1].Heading)
	}
}

func TestSplitRunesPrefersChineseSentenceBoundaries(t *testing.T) {
	input := "第一句话介绍云盘上传流程。第二句话说明文件分片合并逻辑。第三句话补充校验机制。"
	document, err := (PlainText{MaxChars: 30, OverlapChars: 4}).Parse(context.Background(), "zh.txt", "text/plain", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(document.Chunks))
	}
	if !strings.HasSuffix(document.Chunks[0].Text, "。") {
		t.Fatalf("expected first chunk to end at Chinese sentence boundary, got %q", document.Chunks[0].Text)
	}
}
