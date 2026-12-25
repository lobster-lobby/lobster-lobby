package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/crypto/bcrypt"

	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
	"github.com/lobster-lobby/lobster-lobby/services"
)

type mockAuthUserStore struct {
	users map[bson.ObjectID]*models.User
	user  *models.User // convenience single-user seed
}

func newMockAuthUserStore(seed ...*models.User) *mockAuthUserStore {
	m := &mockAuthUserStore{users: make(map[bson.ObjectID]*models.User)}
	for _, u := range seed {
		if u != nil {
			m.users[u.ID] = u
		}
	}
	return m
}

func (m *mockAuthUserStore) allUsers() []*models.User {
	var out []*models.User
	if m.user != nil {
		out = append(out, m.user)
	}
	for _, u := range m.users {
		out = append(out, u)
	}
	return out
}

func (m *mockAuthUserStore) FindByUsername(_ context.Context, username string) (*models.User, error) {
	for _, u := range m.allUsers() {
		if u.Username == username {
			return u, nil
		}
	}
	return nil, nil
}

func (m *mockAuthUserStore) FindByEmail(_ context.Context, email string) (*models.User, error) {
	for _, u := range m.allUsers() {
		if u.Email == email {
			return u, nil
		}
	}
	return nil, nil
}

func (m *mockAuthUserStore) FindByID(_ context.Context, id bson.ObjectID) (*models.User, error) {
	for _, u := range m.allUsers() {
		if u.ID == id {
			return u, nil
		}
	}
	return nil, nil
}

func (m *mockAuthUserStore) Create(_ context.Context, user *models.User) error {
	if user.ID.IsZero() {
		user.ID = bson.NewObjectID()
	}
	if m.users == nil {
		m.users = make(map[bson.ObjectID]*models.User)
	}
	m.users[user.ID] = user
	return nil
}

func (m *mockAuthUserStore) UpdateLastLogin(_ context.Context, _ bson.ObjectID) error {
	return nil
}

type mockRefreshTokenStore struct {
	tokens  map[string]*repository.RefreshToken
	stored  *repository.RefreshToken
	deleted string
}

func newMockRefreshTokenStore() *mockRefreshTokenStore {
	return &mockRefreshTokenStore{tokens: make(map[string]*repository.RefreshToken)}
}

func (m *mockRefreshTokenStore) Create(_ context.Context, rt *repository.RefreshToken) error {
	if m.tokens == nil {
		m.tokens = make(map[string]*repository.RefreshToken)
	}
	m.tokens[rt.Token] = rt
	m.stored = rt
	return nil
}

func (m *mockRefreshTokenStore) FindByToken(_ context.Context, token string) (*repository.RefreshToken, error) {
	if m.tokens != nil {
		if rt, ok := m.tokens[token]; ok {
			return rt, nil
		}
	}
	if m.stored != nil && m.stored.Token == token && m.deleted != token {
		return m.stored, nil
	}
	return nil, nil
}

func (m *mockRefreshTokenStore) DeleteByToken(_ context.Context, token string) error {
	m.deleted = token
	if m.tokens != nil {
		delete(m.tokens, token)
	}
	if m.stored != nil && m.stored.Token == token {
		m.stored = nil
	}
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

func newTestJWTService() *services.JWTService {
	return services.NewJWTService(strings.Repeat("k", 32))
}

func newSeededUser(t *testing.T, username, email, password, role string) *models.User {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	return &models.User{
		ID:           bson.NewObjectID(),
		Username:     username,
		Email:        email,
		PasswordHash: string(hash),
		Type:         "human",
		Role:         role,
	}
}

func TestAuthRefreshCookie_SameSiteOnSetAndClear(t *testing.T) {
	user := newSeededUser(t, "testuser", "test@example.com", "test-password-123", "user")
	jwtSvc := newTestJWTService()

	t.Run("login sets SameSite=Lax and Secure in production", func(t *testing.T) {
		tokenStore := newMockRefreshTokenStore()
		h := NewAuthHandler(newMockAuthUserStore(user), tokenStore, jwtSvc, "production")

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
		tokenStore := newMockRefreshTokenStore()
		h := NewAuthHandler(newMockAuthUserStore(user), tokenStore, jwtSvc, "production")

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

func TestAuthHandler_Register(t *testing.T) {
	jwtSvc := newTestJWTService()

	t.Run("registers valid human account and issues tokens", func(t *testing.T) {
		userStore := newMockAuthUserStore()
		tokenStore := newMockRefreshTokenStore()
		h := NewAuthHandler(userStore, tokenStore, jwtSvc, "development")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(
			http.MethodPost,
			"/api/auth/register",
			bytes.NewBufferString(`{"username":"new_user1","email":"new@example.com","password":"strong-password","type":"human"}`),
		)
		c.Request.Header.Set("Content-Type", "application/json")

		h.Register(c)

		if w.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d; body: %s", w.Code, w.Body.String())
		}

		var body struct {
			Token string      `json:"token"`
			User  models.User `json:"user"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}
		if body.Token == "" {
			t.Fatal("expected non-empty access token")
		}
		claims, err := jwtSvc.ValidateAccessToken(body.Token)
		if err != nil {
			t.Fatalf("returned access token failed validation: %v", err)
		}
		if claims.Username != "new_user1" {
			t.Errorf("expected claims username new_user1, got %q", claims.Username)
		}

		ck := findCookie(w.Result().Cookies(), refreshCookieName)
		if ck == nil || ck.Value == "" {
			t.Fatal("expected refresh_token cookie to be set")
		}
		if tokenStore.stored == nil || tokenStore.stored.Token != ck.Value {
			t.Error("expected refresh token to be persisted in store")
		}
	})

	t.Run("registers agent account without email", func(t *testing.T) {
		userStore := newMockAuthUserStore()
		tokenStore := newMockRefreshTokenStore()
		h := NewAuthHandler(userStore, tokenStore, jwtSvc, "development")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(
			http.MethodPost,
			"/api/auth/register",
			bytes.NewBufferString(`{"username":"agent_bot","password":"strong-password","type":"agent"}`),
		)
		c.Request.Header.Set("Content-Type", "application/json")

		h.Register(c)

		if w.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d; body: %s", w.Code, w.Body.String())
		}
	})

	t.Run("rejects invalid registration payloads", func(t *testing.T) {
		cases := []struct {
			name string
			body string
		}{
			{"short username", `{"username":"ab","email":"a@example.com","password":"strong-password"}`},
			{"human missing email", `{"username":"validuser","password":"strong-password","type":"human"}`},
			{"short password", `{"username":"validuser","email":"a@example.com","password":"short"}`},
			{"invalid account type", `{"username":"validuser","email":"a@example.com","password":"strong-password","type":"robot"}`},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				h := NewAuthHandler(newMockAuthUserStore(), newMockRefreshTokenStore(), jwtSvc, "development")
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/register", bytes.NewBufferString(tc.body))
				c.Request.Header.Set("Content-Type", "application/json")

				h.Register(c)

				if w.Code != http.StatusBadRequest {
					t.Errorf("expected 400 for %s, got %d; body: %s", tc.name, w.Code, w.Body.String())
				}
			})
		}
	})

	t.Run("rejects duplicate username and duplicate email with 409", func(t *testing.T) {
		existing := newSeededUser(t, "taken_user", "taken@example.com", "strong-password", "user")
		h := NewAuthHandler(newMockAuthUserStore(existing), newMockRefreshTokenStore(), jwtSvc, "development")

		for _, body := range []string{
			`{"username":"taken_user","email":"other@example.com","password":"strong-password"}`,
			`{"username":"other_user","email":"taken@example.com","password":"strong-password"}`,
		} {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/register", bytes.NewBufferString(body))
			c.Request.Header.Set("Content-Type", "application/json")

			h.Register(c)

			if w.Code != http.StatusConflict {
				t.Errorf("expected 409 for %s, got %d; body: %s", body, w.Code, w.Body.String())
			}
		}
	})
}

func TestAuthHandler_Login(t *testing.T) {
	user := newSeededUser(t, "alice_user", "alice@example.com", "correct-password", "user")
	jwtSvc := newTestJWTService()

	t.Run("succeeds with username, email, or identifier and good password", func(t *testing.T) {
		payloads := []string{
			`{"username":"alice_user","password":"correct-password"}`,
			`{"email":"alice@example.com","password":"correct-password"}`,
			`{"identifier":"alice@example.com","password":"correct-password"}`,
			`{"identifier":"alice_user","password":"correct-password"}`,
		}

		for _, payload := range payloads {
			tokenStore := newMockRefreshTokenStore()
			h := NewAuthHandler(newMockAuthUserStore(user), tokenStore, jwtSvc, "development")

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(payload))
			c.Request.Header.Set("Content-Type", "application/json")

			h.Login(c)

			if w.Code != http.StatusOK {
				t.Fatalf("payload %s: expected 200, got %d; body: %s", payload, w.Code, w.Body.String())
			}

			var body struct {
				Token string `json:"token"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Token == "" {
				t.Fatalf("payload %s: expected non-empty token in response", payload)
			}
			if ck := findCookie(w.Result().Cookies(), refreshCookieName); ck == nil || ck.Value == "" {
				t.Fatalf("payload %s: expected refresh_token cookie", payload)
			}
		}
	})

	t.Run("rejects bad password with 401", func(t *testing.T) {
		tokenStore := newMockRefreshTokenStore()
		h := NewAuthHandler(newMockAuthUserStore(user), tokenStore, jwtSvc, "development")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"alice_user","password":"wrong-password"}`))
		c.Request.Header.Set("Content-Type", "application/json")

		h.Login(c)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d; body: %s", w.Code, w.Body.String())
		}
		if ck := findCookie(w.Result().Cookies(), refreshCookieName); ck != nil {
			t.Error("expected no refresh cookie on failed login")
		}
	})

	t.Run("rejects unknown user with 401", func(t *testing.T) {
		h := NewAuthHandler(newMockAuthUserStore(user), newMockRefreshTokenStore(), jwtSvc, "development")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"nobody","password":"correct-password"}`))
		c.Request.Header.Set("Content-Type", "application/json")

		h.Login(c)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", w.Code)
		}
	})

	t.Run("rejects missing identifier with 400", func(t *testing.T) {
		h := NewAuthHandler(newMockAuthUserStore(user), newMockRefreshTokenStore(), jwtSvc, "development")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"password":"correct-password"}`))
		c.Request.Header.Set("Content-Type", "application/json")

		h.Login(c)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})
}

func TestAuthHandler_Refresh(t *testing.T) {
	user := newSeededUser(t, "refresh_user", "refresh@example.com", "correct-password", "user")
	jwtSvc := newTestJWTService()

	t.Run("rotates valid refresh token and issues new access token", func(t *testing.T) {
		tokenStore := newMockRefreshTokenStore()
		if err := tokenStore.Create(context.Background(), &repository.RefreshToken{
			Token:     "valid-refresh-token",
			UserID:    user.ID,
			ExpiresAt: time.Now().Add(24 * time.Hour),
		}); err != nil {
			t.Fatalf("seed refresh token: %v", err)
		}
		h := NewAuthHandler(newMockAuthUserStore(user), tokenStore, jwtSvc, "development")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
		c.Request.AddCookie(&http.Cookie{Name: refreshCookieName, Value: "valid-refresh-token"})

		h.Refresh(c)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d; body: %s", w.Code, w.Body.String())
		}

		var body struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Token == "" {
			t.Fatalf("expected non-empty access token, got %q", w.Body.String())
		}

		newCookie := findCookie(w.Result().Cookies(), refreshCookieName)
		if newCookie == nil || newCookie.Value == "" || newCookie.Value == "valid-refresh-token" {
			t.Fatalf("expected rotated refresh_token cookie, got %v", newCookie)
		}

		// Reusing the old (rotated) refresh token must fail with 401.
		w2 := httptest.NewRecorder()
		c2, _ := gin.CreateTestContext(w2)
		c2.Request = httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
		c2.Request.AddCookie(&http.Cookie{Name: refreshCookieName, Value: "valid-refresh-token"})

		h.Refresh(c2)

		if w2.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 when reusing rotated refresh token, got %d; body: %s", w2.Code, w2.Body.String())
		}
	})

	t.Run("rejects expired refresh token with 401", func(t *testing.T) {
		tokenStore := newMockRefreshTokenStore()
		if err := tokenStore.Create(context.Background(), &repository.RefreshToken{
			Token:     "expired-refresh-token",
			UserID:    user.ID,
			ExpiresAt: time.Now().Add(-1 * time.Hour),
		}); err != nil {
			t.Fatalf("seed expired refresh token: %v", err)
		}
		h := NewAuthHandler(newMockAuthUserStore(user), tokenStore, jwtSvc, "development")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
		c.Request.AddCookie(&http.Cookie{Name: refreshCookieName, Value: "expired-refresh-token"})

		h.Refresh(c)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for expired refresh token, got %d; body: %s", w.Code, w.Body.String())
		}
		if tokenStore.deleted != "expired-refresh-token" {
			t.Error("expected expired refresh token to be deleted from store")
		}
	})

	t.Run("rejects revoked or unknown refresh token with 401", func(t *testing.T) {
		tokenStore := newMockRefreshTokenStore()
		h := NewAuthHandler(newMockAuthUserStore(user), tokenStore, jwtSvc, "development")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
		c.Request.AddCookie(&http.Cookie{Name: refreshCookieName, Value: "revoked-token"})

		h.Refresh(c)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for revoked/unknown token, got %d; body: %s", w.Code, w.Body.String())
		}
	})

	t.Run("returns 401 instead of 400 when called without cookie and without JSON body", func(t *testing.T) {
		h := NewAuthHandler(newMockAuthUserStore(user), newMockRefreshTokenStore(), jwtSvc, "development")

		for _, tc := range []struct {
			name string
			body *bytes.Buffer
		}{
			{"nil body", nil},
			{"empty JSON object", bytes.NewBufferString(`{}`)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				if tc.body == nil {
					c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
				} else {
					c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/refresh", tc.body)
					c.Request.Header.Set("Content-Type", "application/json")
				}

				h.Refresh(c)

				if w.Code != http.StatusUnauthorized {
					t.Fatalf("expected 401 (not 400) when refresh cookie is absent, got %d; body: %s", w.Code, w.Body.String())
				}
			})
		}
	})
}

func TestAuthHandler_Logout(t *testing.T) {
	user := newSeededUser(t, "logout_user", "logout@example.com", "correct-password", "user")
	jwtSvc := newTestJWTService()

	t.Run("revokes refresh token so subsequent refresh returns 401", func(t *testing.T) {
		tokenStore := newMockRefreshTokenStore()
		if err := tokenStore.Create(context.Background(), &repository.RefreshToken{
			Token:     "active-refresh-token",
			UserID:    user.ID,
			ExpiresAt: time.Now().Add(24 * time.Hour),
		}); err != nil {
			t.Fatalf("seed active refresh token: %v", err)
		}
		h := NewAuthHandler(newMockAuthUserStore(user), tokenStore, jwtSvc, "development")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
		c.Request.AddCookie(&http.Cookie{Name: refreshCookieName, Value: "active-refresh-token"})

		h.Logout(c)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		if tokenStore.deleted != "active-refresh-token" {
			t.Errorf("expected token to be deleted on logout, got %q", tokenStore.deleted)
		}

		// Attempting to refresh after logout must fail with 401.
		w2 := httptest.NewRecorder()
		c2, _ := gin.CreateTestContext(w2)
		c2.Request = httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
		c2.Request.AddCookie(&http.Cookie{Name: refreshCookieName, Value: "active-refresh-token"})

		h.Refresh(c2)

		if w2.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 after logout, got %d", w2.Code)
		}
	})

	t.Run("succeeds cleanly when no refresh cookie is present", func(t *testing.T) {
		h := NewAuthHandler(newMockAuthUserStore(user), newMockRefreshTokenStore(), jwtSvc, "development")

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)

		h.Logout(c)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		if ck := findCookie(w.Result().Cookies(), refreshCookieName); ck == nil || ck.MaxAge >= 0 {
			t.Fatalf("expected cleared refresh cookie, got %v", ck)
		}
	})
}
