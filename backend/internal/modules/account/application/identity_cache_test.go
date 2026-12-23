package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"go-cloud-storage/backend/pkg/utils"
	repository "go-cloud-storage/backend/internal/modules/account/adapters/repository"
	domain "go-cloud-storage/backend/internal/modules/account/domain"
)

type stubIdentityUserRepo struct {
	repository.UserRepository
	user  *domain.User
	err   error
	calls int
}

func (r *stubIdentityUserRepo) GetUserInfoById(int) (*domain.User, error) {
	r.calls++
	return r.user, r.err
}

type memIdentityCache struct {
	entries map[int]IdentitySnapshot
	deleted []int
}

func newMemIdentityCache() *memIdentityCache {
	return &memIdentityCache{entries: map[int]IdentitySnapshot{}}
}

func (m *memIdentityCache) Get(_ context.Context, userID int) (IdentitySnapshot, bool, error) {
	snap, ok := m.entries[userID]
	return snap, ok, nil
}

func (m *memIdentityCache) Set(_ context.Context, userID int, snap IdentitySnapshot, _ time.Duration) error {
	m.entries[userID] = snap
	return nil
}

func (m *memIdentityCache) Delete(_ context.Context, userID int) error {
	m.deleted = append(m.deleted, userID)
	delete(m.entries, userID)
	return nil
}

func TestResolveIdentityUsesCacheAndFallsBackOnMiss(t *testing.T) {
	hash := "stored-bcrypt-hash"
	version := utils.CredentialVersion(hash)
	repo := &stubIdentityUserRepo{user: &domain.User{Id: 42, Password: hash, RootFolderId: "root-42"}}
	cache := newMemIdentityCache()
	svc := &userService{userRepo: repo, identityCache: cache}

	// First call misses cache -> hits DB once and populates cache.
	snap, err := svc.ResolveIdentity(context.Background(), 42, version)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if snap.RootFolderID != "root-42" || snap.CredentialVersion != version {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if repo.calls != 1 {
		t.Fatalf("expected 1 DB call on cache miss, got %d", repo.calls)
	}

	// Second call hits cache -> zero DB calls.
	snap, err = svc.ResolveIdentity(context.Background(), 42, version)
	if err != nil || snap.RootFolderID != "root-42" {
		t.Fatalf("cache hit failed: snap=%+v err=%v", snap, err)
	}
	if repo.calls != 1 {
		t.Fatalf("expected cache hit to skip DB, got %d calls", repo.calls)
	}

	// Wrong version rejected immediately on cache hit.
	if _, err := svc.ResolveIdentity(context.Background(), 42, "wrong-version"); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("expected ErrSessionInvalid, got %v", err)
	}

	// After invalidation + DB outage, error surfaces as dependency failure (not ErrSessionInvalid).
	svc.invalidateIdentityCache(42)
	repo.err = errors.New("mysql down")
	if _, err := svc.ResolveIdentity(context.Background(), 42, version); err == nil || errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("expected dependency error, got %v", err)
	}
}
