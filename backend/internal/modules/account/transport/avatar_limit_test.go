package transport

import (
	"bytes"
	"github.com/gin-gonic/gin"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
)

type trackedBody struct {
	read   int
	reader io.Reader
}

func (b *trackedBody) Read(p []byte) (int, error) { n, e := b.reader.Read(p); b.read += n; return n, e }
func (b *trackedBody) Close() error               { return nil }
func TestAvatarRejectsOversizeBeforeReading(t *testing.T) {
	body := &trackedBody{reader: strings.NewReader("ignored")}
	req := httptest.NewRequest("POST", "/avatar", body)
	req.ContentLength = 7 << 20
	r := gin.New()
	r.POST("/avatar", NewUserController(nil).UpdateAvatar)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 413 || body.read != 0 {
		t.Fatalf("code=%d bytes=%d", w.Code, body.read)
	}
}
func TestAvatarChunkedBodyIsBounded(t *testing.T) {
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	f, _ := m.CreateFormFile("avatar", "a.png")
	_, _ = io.Copy(f, io.LimitReader(zeroReader{}, 8<<20))
	m.Close()
	body := &trackedBody{reader: bytes.NewReader(b.Bytes())}
	req := httptest.NewRequest("POST", "/avatar", body)
	req.ContentLength = -1
	req.Header.Set("Content-Type", m.FormDataContentType())
	r := gin.New()
	r.POST("/avatar", NewUserController(nil).UpdateAvatar)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 413 || body.read > (6<<20)+1 {
		t.Fatalf("code=%d read=%d", w.Code, body.read)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }
