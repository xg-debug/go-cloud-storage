package parser

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func buildTestDOCX(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDOCXExtractsHeadingsParagraphsAndTables(t *testing.T) {
	xmlBody := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p>
      <w:pPr><w:pStyle w:val="Heading1"/></w:pPr>
      <w:r><w:t>项目背景</w:t></w:r>
    </w:p>
    <w:p>
      <w:r><w:t>云盘支持全文检索与权限校验。</w:t></w:r>
    </w:p>
    <w:tbl>
      <w:tr>
        <w:tc><w:p><w:r><w:t>模块</w:t></w:r></w:p></w:tc>
        <w:tc><w:p><w:r><w:t>状态</w:t></w:r></w:p></w:tc>
      </w:tr>
      <w:tr>
        <w:tc><w:p><w:r><w:t>AI 搜索</w:t></w:r></w:p></w:tc>
        <w:tc><w:p><w:r><w:t>已就绪</w:t></w:r></w:p></w:tc>
      </w:tr>
    </w:tbl>
  </w:body>
</w:document>`

	data := buildTestDOCX(t, map[string]string{"word/document.xml": xmlBody})
	parsed, err := (DOCX{MaxChars: 2400, OverlapChars: 300}).Parse(context.Background(), "spec.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(parsed.Chunks))
	}
	chunk := parsed.Chunks[0]
	if chunk.Heading != "项目背景" {
		t.Fatalf("expected heading 项目背景, got %q", chunk.Heading)
	}
	if !strings.Contains(chunk.Text, "云盘支持全文检索与权限校验。") || !strings.Contains(chunk.Text, "AI 搜索 | 已就绪") {
		t.Fatalf("unexpected docx extracted text: %q", chunk.Text)
	}
}

func TestDOCXRejectsInvalidZipMissingDocumentBombAndEmpty(t *testing.T) {
	if _, err := (DOCX{}).Parse(context.Background(), "bad.docx", "", strings.NewReader("not-a-zip")); !errors.Is(err, ErrInvalidDocument) {
		t.Fatalf("corrupt zip error = %v", err)
	}
	noDoc := buildTestDOCX(t, map[string]string{"[Content_Types].xml": "<Types/>"})
	if _, err := (DOCX{}).Parse(context.Background(), "missing.docx", "", bytes.NewReader(noDoc)); !errors.Is(err, ErrInvalidDocument) {
		t.Fatalf("missing document.xml error = %v", err)
	}
	bombXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + strings.Repeat("A", 1024) + `</w:t></w:r></w:p></w:body></w:document>`
	bomb := buildTestDOCX(t, map[string]string{"word/document.xml": bombXML})
	if _, err := (DOCX{MaxUncompressedBytes: 128}).Parse(context.Background(), "bomb.docx", "", bytes.NewReader(bomb)); !errors.Is(err, ErrDocumentTooLarge) {
		t.Fatalf("zip bomb error = %v", err)
	}
	emptyXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>   </w:t></w:r></w:p></w:body></w:document>`
	empty := buildTestDOCX(t, map[string]string{"word/document.xml": emptyXML})
	if _, err := (DOCX{}).Parse(context.Background(), "empty.docx", "", bytes.NewReader(empty)); !errors.Is(err, ErrEmptyDocument) {
		t.Fatalf("empty docx error = %v", err)
	}
}

func TestDOCXSkipsLargeMediaEntriesAndRespectsMaxBytes(t *testing.T) {
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>包含大图的产品方案正文。</w:t></w:r></w:p>
  </w:body>
</w:document>`
	// 构造超过 MaxUncompressedBytes 的媒体文件，验证只解压 word/document.xml 时不会误判为 zip bomb。
	var largeMedia strings.Builder
	for i := 0; i < 4096; i++ {
		largeMedia.WriteByte(byte('A' + (i*7+13)%26))
	}
	data := buildTestDOCX(t, map[string]string{
		"word/document.xml":    docXML,
		"word/media/large.bin": largeMedia.String(),
	})

	parsed, err := (DOCX{MaxBytes: int64(len(data) + 128), MaxUncompressedBytes: 512}).Parse(
		context.Background(), "with-image.docx", "", bytes.NewReader(data),
	)
	if err != nil {
		t.Fatalf("expected large media entry to be ignored, got error = %v", err)
	}
	if len(parsed.Chunks) != 1 || !strings.Contains(parsed.Chunks[0].Text, "包含大图的产品方案正文。") {
		t.Fatalf("unexpected parsed chunks: %+v", parsed.Chunks)
	}

	if _, err := (DOCX{MaxBytes: int64(len(data) - 1)}).Parse(context.Background(), "oversize.docx", "", bytes.NewReader(data)); !errors.Is(err, ErrDocumentTooLarge) {
		t.Fatalf("expected ErrDocumentTooLarge when package exceeds MaxBytes, got %v", err)
	}
}
