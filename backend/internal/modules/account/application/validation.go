package application

import (
	"bytes"
	"errors"
	"fmt"
	_ "golang.org/x/image/webp"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"
)

var ErrInvalidInput = errors.New("参数无效")

func invalidInput(message string) error { return fmt.Errorf("%w: %s", ErrInvalidInput, message) }
func validateEmail(email string) error {
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 100 || strings.ContainsAny(email, "\r\n") {
		return invalidInput("邮箱格式无效")
	}
	return nil
}
func validateProfile(username, phone string) error {
	if username == "" || !utf8.ValidString(username) || utf8.RuneCountInString(username) > 50 {
		return invalidInput("用户名须为1至50个字符")
	}
	for _, r := range username {
		if unicode.IsControl(r) {
			return invalidInput("用户名包含无效字符")
		}
	}
	if phone != "" {
		digits := strings.TrimPrefix(phone, "+")
		if len(phone) > 20 || len(digits) < 3 {
			return invalidInput("手机号格式无效")
		}
		for _, r := range digits {
			if r < '0' || r > '9' {
				return invalidInput("手机号只能包含数字和开头的加号")
			}
		}
	}
	return nil
}
func validateAvatar(data []byte, ext string) (string, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", invalidInput("头像不是有效图片")
	}
	expected := map[string]string{".jpg": "jpeg", ".jpeg": "jpeg", ".png": "png", ".webp": "webp"}[ext]
	if format != expected {
		return "", invalidInput("图片内容与扩展名不一致")
	}
	// Bound decoded allocation before decoding the complete image.
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 || int64(cfg.Width)*int64(cfg.Height) > 4_000_000 {
		return "", invalidInput("头像像素不能超过400万，单边不能超过4096")
	}
	if _, _, err = image.Decode(bytes.NewReader(data)); err != nil {
		return "", invalidInput("图片内容损坏或不完整")
	}
	return "image/" + format, nil
}
