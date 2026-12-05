package application

import "testing"

func TestSupportedMIMEReflectsCurrentParserAvailability(t *testing.T) {
	for _, name := range []string{"notes.txt", "README.md", "guide.markdown"} {
		if _, ok := SupportedMIME(name, ""); !ok {
			t.Fatalf("expected %s to be supported", name)
		}
	}
	for _, name := range []string{"paper.pdf", "report.docx", "photo.png"} {
		if _, ok := SupportedMIME(name, ""); ok {
			t.Fatalf("%s must remain unsupported until its parser is wired", name)
		}
	}
}
