package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/services"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type mockAPIKeyStore struct {
	mu      sync.Mutex
	keys    map[string]*models.APIKey
	updated []bson.ObjectID
}

func newMockAPIKeyStore(keys ...*models.APIKey) *mockAPIKeyStore {
	m := &mockAPIKeyStore{keys: make(map[string]*models.APIKey)}
	for _, k := range keys {
		if k != nil {
			m.keys[k.KeyPrefix] = k
		}
	}
	return m
}

func (m *mockAPIKeyStore) FindByPrefix(_ context.Context, prefix string) (*models.APIKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.keys[prefix], nil
}

func (m *mockAPIKeyStore) UpdateLastUsed(_ context.Context, id bson.ObjectID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updated = append(m.updated, id)
	return nil
}

func signExpiredJWT(t *testing.T, secret, userID string) string {
	t.Helper()
	claims := services.Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(time.Now().Add(-2 * time.Hour)),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-1 * time.Hour)),
		},
		Type:     "human",
		Role:     "user",
		Username: "expired_user",
		Email:    "expired@example.com",
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("failed to sign expired JWT: %v", err)
	}
	return signed
}

func TestRequireAuth_JWT(t *testing.T) {
	secret := strings.Repeat("s", 32)
	jwtSvc := services.NewJWTService(secret)
	apiKeySvc := services.NewAPIKeyService()
	apiKeyStore := newMockAPIKeyStore()

	userID := bson.NewObjectID().Hex()
	validToken, err := jwtSvc.GenerateAccessToken(userID, "human", "user", "alice", "alice@example.com")
	if err != nil {
		t.Fatalf("failed to generate access token: %v", err)
	}
	expiredToken := signExpiredJWT(t, secret, userID)
	wrongSecretToken, err := services.NewJWTService(strings.Repeat("x", 32)).GenerateAccessToken(userID, "human", "user", "alice", "alice@example.com")
	if err != nil {
		t.Fatalf("failed to generate wrong-secret token: %v", err)
	}

	buildRouter := func() *gin.Engine {
		r := gin.New()
		r.GET("/protected", OptionalAuth(jwtSvc, apiKeyStore, apiKeySvc), RequireAuth, func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"userID":     c.GetString(ContextUserID),
				"userType":   c.GetString(ContextUserType),
				"authMethod": c.GetString(ContextAuthMethod),
			})
		})
		return r
	}

	t.Run("missing authorization returns 401", func(t *testing.T) {
		r := buildRouter()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", w.Code)
		}
	})

	t.Run("invalid JWT returns 401", func(t *testing.T) {
		r := buildRouter()
		for _, header := range []string{"Bearer not-a-jwt", "Bearer " + wrongSecretToken, "Basic dXNlcjpwYXNz"} {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/protected", nil)
			req.Header.Set("Authorization", header)
			r.ServeHTTP(w, req)

			if w.Code != http.StatusUnauthorized {
				t.Errorf("header %q: expected 401, got %d", header, w.Code)
			}
		}
	})

	t.Run("expired JWT returns 401", func(t *testing.T) {
		r := buildRouter()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer "+expiredToken)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for expired JWT, got %d", w.Code)
		}
	})

	t.Run("valid JWT allows request and sets context", func(t *testing.T) {
		r := buildRouter()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer "+validToken)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d; body: %s", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), userID) || !strings.Contains(w.Body.String(), `"jwt"`) {
			t.Errorf("unexpected response body: %s", w.Body.String())
		}
	})
}

func TestRequireAuth_APIKey(t *testing.T) {
	jwtSvc := services.NewJWTService(strings.Repeat("s", 32))
	apiKeySvc := services.NewAPIKeyService()

	validFull, validPrefix, validHash, err := apiKeySvc.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey failed: %v", err)
	}
	revokedFull, revokedPrefix, revokedHash, err := apiKeySvc.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey failed: %v", err)
	}
	expiredFull, expiredPrefix, expiredHash, err := apiKeySvc.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey failed: %v", err)
	}

	userID := bson.NewObjectID()
	past := time.Now().Add(-1 * time.Hour)
	future := time.Now().Add(24 * time.Hour)
	recent := time.Now()

	store := newMockAPIKeyStore(
		&models.APIKey{
			ID:         bson.NewObjectID(),
			UserID:     userID,
			KeyPrefix:  validPrefix,
			KeyHash:    validHash,
			Revoked:    false,
			ExpiresAt:  &future,
			LastUsedAt: &recent,
			RateLimit:  120,
		},
		&models.APIKey{
			ID:        bson.NewObjectID(),
			UserID:    userID,
			KeyPrefix: revokedPrefix,
			KeyHash:   revokedHash,
			Revoked:   true,
		},
		&models.APIKey{
			ID:        bson.NewObjectID(),
			UserID:    userID,
			KeyPrefix: expiredPrefix,
			KeyHash:   expiredHash,
			Revoked:   false,
			ExpiresAt: &past,
		},
	)

	r := gin.New()
	r.GET("/protected", OptionalAuth(jwtSvc, store, apiKeySvc), RequireAuth, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"userID":     c.GetString(ContextUserID),
			"userType":   c.GetString(ContextUserType),
			"authMethod": c.GetString(ContextAuthMethod),
			"rateLimit":  c.GetInt("apiKeyRateLimit"),
		})
	})

	t.Run("valid API key authenticates as agent", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("X-API-Key", validFull)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 for valid API key, got %d; body: %s", w.Code, w.Body.String())
		}
		body := w.Body.String()
		if !strings.Contains(body, userID.Hex()) || !strings.Contains(body, `"apikey"`) || !strings.Contains(body, `"agent"`) {
			t.Errorf("unexpected response body: %s", body)
		}
	})

	t.Run("revoked API key returns 401", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("X-API-Key", revokedFull)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for revoked API key, got %d", w.Code)
		}
	})

	t.Run("expired API key returns 401", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("X-API-Key", expiredFull)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for expired API key, got %d", w.Code)
		}
	})

	t.Run("valid prefix with wrong secret returns 401", func(t *testing.T) {
		wrongSecretKey := "ll_" + validPrefix + strings.Repeat("x", 40)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("X-API-Key", wrongSecretKey)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for API key with wrong secret, got %d", w.Code)
		}
	})
}

func TestOptionalAuth(t *testing.T) {
	secret := strings.Repeat("s", 32)
	jwtSvc := services.NewJWTService(secret)
	apiKeySvc := services.NewAPIKeyService()

	validFull, validPrefix, validHash, err := apiKeySvc.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey failed: %v", err)
	}
	userID := bson.NewObjectID()
	recent := time.Now()
	store := newMockAPIKeyStore(&models.APIKey{
		ID:         bson.NewObjectID(),
		UserID:     userID,
		KeyPrefix:  validPrefix,
		KeyHash:    validHash,
		LastUsedAt: &recent,
	})

	validJWT, err := jwtSvc.GenerateAccessToken(userID.Hex(), "human", "user", "bob", "bob@example.com")
	if err != nil {
		t.Fatalf("GenerateAccessToken failed: %v", err)
	}

	r := gin.New()
	r.GET("/public", OptionalAuth(jwtSvc, store, apiKeySvc), func(c *gin.Context) {
		_, hasUser := c.Get(ContextUserID)
		c.JSON(http.StatusOK, gin.H{
			"authenticated": hasUser,
			"userID":        c.GetString(ContextUserID),
			"authMethod":    c.GetString(ContextAuthMethod),
		})
	})

	t.Run("allows unauthenticated request without setting user context", func(t *testing.T) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/public", nil))

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		if !strings.Contains(w.Body.String(), `"authenticated":false`) {
			t.Errorf("expected unauthenticated context, got: %s", w.Body.String())
		}
	})

	t.Run("allows invalid JWT without setting user context", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/public", nil)
		req.Header.Set("Authorization", "Bearer invalid-token")
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		if !strings.Contains(w.Body.String(), `"authenticated":false`) {
			t.Errorf("expected unauthenticated context, got: %s", w.Body.String())
		}
	})

	t.Run("populates user context for valid JWT", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/public", nil)
		req.Header.Set("Authorization", "Bearer "+validJWT)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		if !strings.Contains(w.Body.String(), `"authenticated":true`) || !strings.Contains(w.Body.String(), `"jwt"`) {
			t.Errorf("expected JWT auth context, got: %s", w.Body.String())
		}
	})

	t.Run("populates user context for valid API key", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/public", nil)
		req.Header.Set("X-API-Key", validFull)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		if !strings.Contains(w.Body.String(), `"authenticated":true`) || !strings.Contains(w.Body.String(), `"apikey"`) {
			t.Errorf("expected API key auth context, got: %s", w.Body.String())
		}
	})
}
