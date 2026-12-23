package parser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

func buildTestPDF(pageStreams []string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")

	totalObjects := 3 + len(pageStreams)*2
	offsets := make([]int, totalObjects+1)
	writeObj := func(id int, body string) {
		offsets[id] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", id, body)
	}

	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	kids := make([]string, len(pageStreams))
	for i := range pageStreams {
		kids[i] = fmt.Sprintf("%d 0 R", 4+i*2)
	}
	writeObj(2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(pageStreams)))
	writeObj(3, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")

	for i, stream := range pageStreams {
		pageID := 4 + i*2
		contentID := pageID + 1
		writeObj(pageID, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", contentID))
		writeObj(contentID, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	}

	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", totalObjects+1)
	for id := 1; id <= totalObjects; id++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[id])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", totalObjects+1, xrefOffset)
	return buf.Bytes()
}

func TestPDFExtractsTextWithPageNumbers(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext binary not installed")
	}
	pdfBytes := buildTestPDF([]string{
		"BT /F1 12 Tf 72 720 Td (Page one upload guide) Tj ET",
		"BT /F1 12 Tf 72 720 Td (Page two semantic search) Tj ET",
	})
	parsed, err := (PDF{}).Parse(context.Background(), "guide.pdf", "application/pdf", bytes.NewReader(pdfBytes))
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Chunks) != 2 {
		t.Fatalf("expected 2 page chunks, got %d: %+v", len(parsed.Chunks), parsed.Chunks)
	}
	if parsed.Chunks[0].Page != 1 || !strings.Contains(parsed.Chunks[0].Text, "Page one upload guide") {
		t.Fatalf("unexpected first page chunk: %+v", parsed.Chunks[0])
	}
	if parsed.Chunks[1].Page != 2 || !strings.Contains(parsed.Chunks[1].Text, "Page two semantic search") {
		t.Fatalf("unexpected second page chunk: %+v", parsed.Chunks[1])
	}
}

func TestPDFValidationAndErrors(t *testing.T) {
	if _, err := (PDF{Binary: "nonexistent-pdftotext-binary"}).Parse(context.Background(), "a.pdf", "application/pdf", strings.NewReader("%PDF-1.4")); !errors.Is(err, ErrParserUnavailable) {
		t.Fatalf("missing binary error = %v", err)
	}
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext binary not installed")
	}
	if _, err := (PDF{}).Parse(context.Background(), "bad.pdf", "application/pdf", strings.NewReader("not a pdf")); !errors.Is(err, ErrInvalidDocument) {
		t.Fatalf("invalid header error = %v", err)
	}
	if _, err := (PDF{MaxBytes: 4}).Parse(context.Background(), "big.pdf", "application/pdf", strings.NewReader("%PDF-1.4")); !errors.Is(err, ErrDocumentTooLarge) {
		t.Fatalf("oversize error = %v", err)
	}
	emptyPDF := buildTestPDF([]string{"q Q"})
	if _, err := (PDF{}).Parse(context.Background(), "scan.pdf", "application/pdf", bytes.NewReader(emptyPDF)); !errors.Is(err, ErrEmptyDocument) {
		t.Fatalf("empty pdf error = %v", err)
	}
}

func TestCleanPDFPageTextJoinsSoftWrapsAndDropsPageNumbers(t *testing.T) {
	raw := "第 3 页\n三、人工智能引入新的系统性安全\n脆弱点\n生成式大模型已经融入日常软件开发流\n程。\n\nMulti-agent system-\nwide coordination risks.\n- 3 -\n"
	got := cleanPDFPageText(raw)
	if strings.Contains(got, "第 3 页") || strings.Contains(got, "- 3 -") {
		t.Fatalf("page noise line survived cleaning: %q", got)
	}
	if !strings.Contains(got, "三、人工智能引入新的系统性安全脆弱点") {
		t.Fatalf("Chinese soft wrap not merged: %q", got)
	}
	if !strings.Contains(got, "日常软件开发流程。") {
		t.Fatalf("sentence soft wrap not merged: %q", got)
	}
	if !strings.Contains(got, "Multi-agent systemwide coordination risks.") {
		t.Fatalf("English hyphen wrap not merged: %q", got)
	}
}
