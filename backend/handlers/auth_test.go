package handlers

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/crypto/bcrypt"

	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
	"github.com/lobster-lobby/lobster-lobby/services"
)

type mockAuthUserStore struct {
	user *models.User
}

func (m *mockAuthUserStore) FindByUsername(_ context.Context, username string) (*models.User, error) {
	if m.user != nil && m.user.Username == username {
		return m.user, nil
	}
	return nil, nil
}
func (m *mockAuthUserStore) FindByEmail(_ context.Context, email string) (*models.User, error) {
	if m.user != nil && m.user.Email == email {
		return m.user, nil
	}
	return nil, nil
}
func (m *mockAuthUserStore) FindByID(_ context.Context, id bson.ObjectID) (*models.User, error) {
	if m.user != nil && m.user.ID == id {
		return m.user, nil
	}
	return nil, nil
}
func (m *mockAuthUserStore) Create(_ context.Context, user *models.User) error {
	if user.ID.IsZero() {
		user.ID = bson.NewObjectID()
	}
	m.user = user
	return nil
}
func (m *mockAuthUserStore) UpdateLastLogin(_ context.Context, _ bson.ObjectID) error {
	return nil
}

type mockRefreshTokenStore struct {
	stored  *repository.RefreshToken
	deleted string
}

func (m *mockRefreshTokenStore) Create(_ context.Context, rt *repository.RefreshToken) error {
	m.stored = rt
	return nil
}
func (m *mockRefreshTokenStore) FindByToken(_ context.Context, token string) (*repository.RefreshToken, error) {
	if m.stored != nil && m.stored.Token == token {
		return m.stored, nil
	}
	return nil, nil
}
func (m *mockRefreshTokenStore) DeleteByToken(_ context.Context, token string) error {
	m.deleted = token
	return nil
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, ck := range cookies {
		if ck.Name == name {
			return ck
		}
	}
	return nil
}

func TestAuthRefreshCookie_SameSiteOnSetAndClear(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password-123"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	user := &models.User{
		ID:           bson.NewObjectID(),
		Username:     "testuser",
		Email:        "test@example.com",
		PasswordHash: string(hash),
		Type:         "human",
		Role:         "user",
	}

	jwtSvc := services.NewJWTService(strings.Repeat("k", 32))

	t.Run("login sets SameSite=Lax and Secure in production", func(t *testing.T) {
		tokenStore := &mockRefreshTokenStore{}
		h := NewAuthHandler(&mockAuthUserStore{user: user}, tokenStore, jwtSvc, "production")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"testuser","password":"test-password-123"}`))
		c.Request.Header.Set("Content-Type", "application/json")

		h.Login(c)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d; body: %s", w.Code, w.Body.String())
		}

		ck := findCookie(w.Result().Cookies(), refreshCookieName)
		if ck == nil {
			t.Fatalf("expected %s cookie to be set", refreshCookieName)
		}
		if ck.SameSite != http.SameSiteLaxMode {
			t.Errorf("expected SameSite=Lax, got %v", ck.SameSite)
		}
		if !ck.HttpOnly {
			t.Error("expected HttpOnly=true")
		}
		if !ck.Secure {
			t.Error("expected Secure=true in production")
		}
		if ck.Path != "/api/auth" {
			t.Errorf("expected Path=/api/auth, got %q", ck.Path)
		}
	})

	t.Run("logout clears cookie with SameSite=Lax", func(t *testing.T) {
		tokenStore := &mockRefreshTokenStore{}
		h := NewAuthHandler(&mockAuthUserStore{user: user}, tokenStore, jwtSvc, "production")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
		c.Request.AddCookie(&http.Cookie{Name: refreshCookieName, Value: "existing-refresh-token"})

		h.Logout(c)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}

		ck := findCookie(w.Result().Cookies(), refreshCookieName)
		if ck == nil {
			t.Fatalf("expected %s clear cookie to be set", refreshCookieName)
		}
		if ck.SameSite != http.SameSiteLaxMode {
			t.Errorf("expected SameSite=Lax on logout clear cookie, got %v", ck.SameSite)
		}
		if ck.MaxAge >= 0 {
			t.Errorf("expected negative MaxAge on logout clear cookie, got %d", ck.MaxAge)
		}
		if !ck.HttpOnly {
			t.Error("expected HttpOnly=true on logout clear cookie")
		}
		if !ck.Secure {
			t.Error("expected Secure=true on logout clear cookie in production")
		}
	})
}
