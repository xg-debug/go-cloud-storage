package application

import (
	"errors"
	domain "go-cloud-storage/backend/services/user-service/internal/domain"
	"gorm.io/gorm"
	"strings"
	"testing"
)

func TestProfileValidationBeforeDatabaseAccess(t *testing.T) {
	s := &userService{} // invalid input must never reach a database
	for _, tc := range [][2]string{{"", ""}, {"   ", ""}, {strings.Repeat("字", 51), ""}, {"bad\nname", ""}, {"name", "123abc"}, {"name", "++123456"}} {
		if err := s.UpdateUserInfo(1, tc[0], tc[1]); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("%v: %v", tc, err)
		}
	}
	if err := validateProfile("测试用户", "+8613800138000"); err != nil {
		t.Fatal(err)
	}
}
func TestAvatarContentValidation(t *testing.T) {
	for _, tc := range []struct {
		data, ext string
		valid     bool
	}{{avatarPNG(), ".png", true}, {avatarPNG(), ".jpg", false}, {"not an image", ".png", false}, {avatarPNG()[:40], ".png", false}} {
		mime, err := validateAvatar([]byte(tc.data), tc.ext)
		if (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.ext, err)
		}
		if tc.valid && mime != "image/png" {
			t.Fatal(mime)
		}
	}
}
func TestResetLookupFailureDistinction(t *testing.T) {
	for _, cause := range []error{gorm.ErrRecordNotFound, errors.New("offline")} {
		s := &userService{userRepo: resetFailureRepo{err: cause}}
		err := s.ResetPassword("token", "Password123")
		if cause == gorm.ErrRecordNotFound {
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatal(err)
			}
		} else if !errors.Is(err, cause) {
			t.Fatal(err)
		}
	}
}

type resetFailureRepo struct {
	userRepoStub
	err error
}

func (r resetFailureRepo) GetPasswordResetToken(string) (*domain.PasswordResetToken, error) {
	return nil, r.err
}
