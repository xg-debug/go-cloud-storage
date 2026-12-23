package application

import (
	"bytes"
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"mime/multipart"
	"path/filepath"
	"strings"
	"time"

	drivermysql "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	contracts "go-cloud-storage/backend/pkg/contracts"
	ports "go-cloud-storage/backend/pkg/ports"
	"go-cloud-storage/backend/pkg/utils"
	repository "go-cloud-storage/backend/internal/modules/account/adapters/repository"
	domain "go-cloud-storage/backend/internal/modules/account/domain"
	vo "go-cloud-storage/backend/internal/modules/account/domain/vo"
)

type UserService interface {
	ValidateSession(userId int, version string) error
	AuthenticateUser(account, password string) (*domain.User, error)
	RegisterUser(email, pwd, pwdConfirm string) error
	GetProfile(userId int) (*vo.UserProfileResponse, error)
	UpdateUserInfo(userId int, username, phone string) error
	ChangePassword(userId int, oldPassword, newPassword string) error
	UploadAvatar(ctx context.Context, userId int, file multipart.File, header *multipart.FileHeader) (string, error)
	ForgotPassword(email string) error
	ResetPassword(token, newPassword string) error
}

type AccountProvisioner func(tx *gorm.DB, userID int, rootFolderID string) error

type userService struct {
	db            *gorm.DB
	userRepo      repository.UserRepository
	minio         ports.Storage
	emailService  EmailSender
	resetBaseURL  string // 对外访问地址，用于生成密码重置链接
	provisioner   AccountProvisioner
	identityCache IdentityCache
}

type EmailSender interface {
	SendResetPasswordEmail(to, resetLink string) error
}

// IdentityUserService exposes identity validation and snapshot lookup for in-process authentication.
type IdentityUserService interface {
	UserService
	RootFolderID(int) (string, error)
	ResolveIdentity(ctx context.Context, userID int, version string) (IdentitySnapshot, error)
}

func NewIndependentUserService(db *gorm.DB, storage ports.Storage, email EmailSender, baseURL string) IdentityUserService {
	return NewUserService(db, storage, email, baseURL, nil, nil)
}

func NewUserService(db *gorm.DB, storage ports.Storage, email EmailSender, baseURL string, provisioner AccountProvisioner, identityCache IdentityCache) IdentityUserService {
	return &userService{
		db:            db,
		userRepo:      repository.NewUserRepository(db),
		minio:         storage,
		emailService:  email,
		resetBaseURL:  baseURL,
		provisioner:   provisioner,
		identityCache: identityCache,
	}
}

func (s *userService) AuthenticateUser(account, password string) (*domain.User, error) {
	// 1.查找用户：根据邮箱或者手机号
	user, err := s.userRepo.GetUserInfoByAccount(account)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrInvalidCredentials
		}
		return nil, fmt.Errorf("authenticate lookup: %w", err)
	}
	// 2.验证密码
	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(password)); err != nil {
		return nil, ErrInvalidCredentials
	}

	// 3.返回用户ID
	return user, nil
}

var ErrSessionInvalid = contracts.ErrSessionInvalid
var ErrInvalidCredentials = errors.New("invalid credentials")
var ErrAccountConflict = errors.New("账号信息已被使用")

func (s *userService) ResolveIdentity(ctx context.Context, userId int, version string) (IdentitySnapshot, error) {
	if userId <= 0 || version == "" {
		return IdentitySnapshot{}, ErrSessionInvalid
	}
	if s.identityCache != nil {
		if snap, hit, err := s.identityCache.Get(ctx, userId); err == nil && hit {
			if !hmac.Equal([]byte(version), []byte(snap.CredentialVersion)) {
				return IdentitySnapshot{}, ErrSessionInvalid
			}
			return snap, nil
		}
	}
	user, err := s.userRepo.GetUserInfoById(userId)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return IdentitySnapshot{}, err
	}
	if err != nil || user == nil {
		return IdentitySnapshot{}, ErrSessionInvalid
	}
	snap := IdentitySnapshot{
		CredentialVersion: utils.CredentialVersion(user.Password),
		RootFolderID:      user.RootFolderId,
	}
	if s.identityCache != nil {
		cacheCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = s.identityCache.Set(cacheCtx, userId, snap, DefaultIdentityCacheTTL)
		cancel()
	}
	if snap.CredentialVersion == "" || !hmac.Equal([]byte(version), []byte(snap.CredentialVersion)) {
		return IdentitySnapshot{}, ErrSessionInvalid
	}
	return snap, nil
}

func (s *userService) ValidateSession(userId int, version string) error {
	_, err := s.ResolveIdentity(context.Background(), userId, version)
	return err
}

func (s *userService) RegisterUser(email, pwd, pwdConfirm string) error {
	// 1.密码一致性验证
	if err := validateEmail(email); err != nil {
		return err
	}
	if pwd != pwdConfirm {
		return invalidInput("两次输入的密码不一致")
	}
	if err := validatePassword(pwd); err != nil {
		return err
	}
	// 2.检查邮箱是否已注册
	exist, err := s.userRepo.EmailExists(email)
	if err != nil {
		return fmt.Errorf("check email: %w", err)
	}
	if exist {
		return ErrAccountConflict
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(pwd), bcrypt.DefaultCost)
	if err != nil {
		return errors.New("密码加密失败")
	}

	// 3.生成username (User+邮箱前缀+随机数)
	username := generateUsername(email)
	user := domain.User{
		Username:     username,
		Email:        email,
		Phone:        nil,
		Password:     string(hashedPassword),
		Avatar:       "https://cube.elemecdn.com/3/7c/3ea6beec64369c2642b92c6726f1epng.png",
		RegisterTime: time.Now(),
	}

	user.RootFolderId = utils.NewUUID()
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&user).Error; err != nil {
			return err
		}
		if s.provisioner != nil {
			return s.provisioner(tx, user.Id, user.RootFolderId)
		}
		return nil
	})
	return accountWriteError(err)
}

func (s *userService) GetProfile(userId int) (*vo.UserProfileResponse, error) {
	user, err := s.userRepo.GetUserInfoById(userId)
	if err != nil {
		return nil, fmt.Errorf("获取当前用户信息失败: %w", err)
	}
	// 私有桶下头像也需要预签名 URL（24h 有效，每次请求重新生成）
	avatar := user.Avatar
	if s.minio != nil {
		avatar = s.minio.PresignStoredObjectURL(context.Background(), user.Avatar, 24*time.Hour)
	}
	profile := &vo.UserProfileResponse{
		Id:       user.Id,
		Username: user.Username,
		Email:    user.Email,
		Phone: func() string { // 避免空指针的问题
			if user.Phone != nil {
				return *user.Phone
			}
			return ""
		}(),
		Avatar:       avatar,
		OpenId:       user.OpenId,
		RegisterTime: user.RegisterTime.Format(time.RFC3339),
		RootFolderId: user.RootFolderId,
	}
	return profile, nil
}

func (s *userService) UpdateUserInfo(userId int, username, phone string) error {
	username = strings.TrimSpace(username)
	phone = strings.TrimSpace(phone)
	if err := validateProfile(username, phone); err != nil {
		return err
	}
	user, err := s.userRepo.GetUserInfoById(userId)
	if err != nil {
		return err
	}
	user.Username = username
	phone = strings.TrimSpace(phone)
	user.Phone = nil
	if phone != "" {
		user.Phone = &phone
	}
	return accountWriteError(s.db.Model(&domain.User{}).Where("id = ?", userId).Updates(map[string]interface{}{"username": user.Username, "phone": user.Phone}).Error)
}

func (s *userService) ChangePassword(userId int, oldPassword, newPassword string) error {
	user, err := s.userRepo.GetUserInfoById(userId)
	if err != nil {
		return err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(oldPassword)); err != nil {
		return errors.New("旧密码错误")
	}
	if err := validatePassword(newPassword); err != nil {
		return err
	}
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return errors.New("密码加密失败")
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&domain.User{}).Where("id = ? AND password = ?", userId, user.Password).Update("password", string(hashedPassword))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("密码已发生变更，请重新登录")
		}
		return tx.Model(&domain.PasswordResetToken{}).Where("user_id = ? AND used = ?", userId, false).Update("used", true).Error
	})
	if err == nil {
		s.invalidateIdentityCache(userId)
	}
	return err
}

func (s *userService) ForgotPassword(email string) error {
	if err := validateEmail(email); err != nil {
		return err
	}
	user, err := s.userRepo.GetUserInfoByEmail(email)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reset account lookup: %w", err)
	}
	token, err := utils.GenerateResetToken(user.Id, 30*time.Minute)
	if err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		record := domain.PasswordResetToken{UserId: user.Id, Token: token, ExpiresAt: time.Now().Add(30 * time.Minute)}
		if err := tx.Create(&record).Error; err != nil {
			return err
		}
		return tx.Create(&domain.ResetEmailJob{ID: uuid.NewString(), TokenID: record.Id, NextAttemptAt: time.Now()}).Error
	})
}

func (s *userService) ResetPassword(token, newPassword string) error {
	resetToken, err := s.userRepo.GetPasswordResetToken(token)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return invalidInput("无效的重置链接")
		}
		return fmt.Errorf("reset token lookup: %w", err)
	}

	if time.Now().After(resetToken.ExpiresAt) {
		return invalidInput("重置链接已过期")
	}

	if err := validatePassword(newPassword); err != nil {
		return err
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return errors.New("密码加密失败")
	}

	err = s.db.Transaction(func(tx *gorm.DB) error {
		var user domain.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, resetToken.UserId).Error; err != nil {
			return err
		}
		result := tx.Model(&domain.PasswordResetToken{}).Where("id = ? AND used = ? AND expires_at > ?", resetToken.Id, false, time.Now()).Update("used", true)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return invalidInput("重置链接已失效")
		}
		if err := tx.Model(&user).Update("password", string(hashedPassword)).Error; err != nil {
			return err
		}
		return tx.Model(&domain.PasswordResetToken{}).Where("user_id = ? AND used = ?", user.Id, false).Update("used", true).Error
	})
	if err == nil {
		s.invalidateIdentityCache(resetToken.UserId)
	}
	return err
}

func (s *userService) invalidateIdentityCache(userID int) {
	if s.identityCache == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.identityCache.Delete(ctx, userID)
}

// validatePassword 密码强度校验：至少 8 位且同时包含大小写字母和数字
func validatePassword(pwd string) error {
	if len(pwd) > 72 {
		return invalidInput("密码不能超过72字节")
	}
	if len(pwd) < 8 {
		return invalidInput("密码至少8个字符")
	}
	hasLower := false
	hasUpper := false
	hasDigit := false
	for _, c := range pwd {
		switch {
		case c >= 'a' && c <= 'z':
			hasLower = true
		case c >= 'A' && c <= 'Z':
			hasUpper = true
		case c >= '0' && c <= '9':
			hasDigit = true
		}
	}
	if !hasLower || !hasUpper || !hasDigit {
		return invalidInput("密码必须同时包含大小写字母和数字")
	}
	return nil
}

func (s *userService) UploadAvatar(ctx context.Context, userId int, file multipart.File, header *multipart.FileHeader) (string, error) {
	// Validate at the application boundary; the storage service only sees objects.
	if header == nil || header.Size > 5*1024*1024 {
		return "", invalidInput("头像大小不能超过5MB")
	}
	ext := strings.ToLower(filepath.Ext(header.Filename))
	if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
		return "", invalidInput("不支持的头像格式")
	}
	data, err := io.ReadAll(io.LimitReader(file, 5*1024*1024+1))
	if err != nil {
		return "", err
	}
	if len(data) > 5*1024*1024 {
		return "", invalidInput("头像大小不能超过5MB")
	}
	contentType, err := validateAvatar(data, ext)
	if err != nil {
		return "", err
	}
	avatarKey := fmt.Sprintf("avatars/%d/%s%s", userId, uuid.NewString(), ext)
	_, err = s.minio.PutObjectStream(ctx, avatarKey, bytes.NewReader(data), int64(len(data)), contentType)

	if err != nil {
		return "", err
	}
	avatarURL := s.minio.GenerateObjectURL(avatarKey)
	if avatarURL == "" {
		return "", errors.New("生成头像地址失败")
	}
	// 更新数据库
	if err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current domain.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, userId).Error; err != nil {
			return err
		}
		oldAvatar := current.Avatar
		if err := tx.Model(&current).Update("avatar", avatarURL).Error; err != nil {
			return err
		}
		if key := ownedAvatarKey(oldAvatar, userId); key != "" {
			return tx.Create(&domain.AvatarDeletion{ID: uuid.NewString(), UserID: userId, ObjectKey: key, NextAttemptAt: time.Now()}).Error
		}
		return nil
	}); err != nil {
		// A commit response may be lost after success. Never delete the new object here; reconciliation reports unreferenced objects.
		return "", fmt.Errorf("更新用户头像失败: %w", err)
	}
	// 私有桶下返回预签名 URL 供前端立即展示
	return s.minio.PresignStoredObjectURL(ctx, avatarURL, 24*time.Hour), nil
}

// generateUsername 生成用户名
func generateUsername(email string) string {
	prefix := strings.Split(email, "@")[0]
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	return fmt.Sprintf("User_%s%04d", prefix, rng.Intn(10000))
}

func (s *userService) RootFolderID(userID int) (string, error) {
	user, err := s.userRepo.GetUserInfoById(userID)
	if err != nil {
		return "", err
	}
	return user.RootFolderId, nil
}

func accountWriteError(err error) error {
	var duplicate *drivermysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 {
		return ErrAccountConflict
	}
	return err
}
