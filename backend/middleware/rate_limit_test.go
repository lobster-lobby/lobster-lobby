package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRateLimiter(t *testing.T) {
	t.Run("AllowsWithinLimit", func(t *testing.T) {
		rl := NewRateLimiter()
		for i := 0; i < 60; i++ {
			allowed, _ := rl.Allow("test-key", 60)
			if !allowed {
				t.Fatalf("expected request %d to be allowed", i+1)
			}
		}
	})

	t.Run("BlocksOverLimit", func(t *testing.T) {
		rl := NewRateLimiter()
		// Exhaust the bucket
		for i := 0; i < 60; i++ {
			rl.Allow("test-key-2", 60)
		}
		allowed, retryAfter := rl.Allow("test-key-2", 60)
		if allowed {
			t.Fatal("expected request to be blocked after exceeding limit")
		}
		if retryAfter <= 0 {
			t.Errorf("expected positive retryAfter, got %f", retryAfter)
		}
	})

	t.Run("SeparateKeysIndependent", func(t *testing.T) {
		rl := NewRateLimiter()
		// Exhaust key A
		for i := 0; i < 60; i++ {
			rl.Allow("key-a", 60)
		}
		// Key B should still work
		allowed, _ := rl.Allow("key-b", 60)
		if !allowed {
			t.Fatal("expected different key to be independent")
		}
	})

	t.Run("CustomRateLimit", func(t *testing.T) {
		rl := NewRateLimiter()
		// Use a rate of 10/min
		for i := 0; i < 10; i++ {
			allowed, _ := rl.Allow("custom-key", 10)
			if !allowed {
				t.Fatalf("expected request %d to be allowed with limit 10", i+1)
			}
		}
		allowed, _ := rl.Allow("custom-key", 10)
		if allowed {
			t.Fatal("expected request to be blocked after exceeding custom limit")
		}
	})
}

func TestAuthenticatedBudgetsIndependentOfIP(t *testing.T) {
	r := gin.New()
	limiter := NewRateLimiter()
	r.Use(func(c *gin.Context) {
		switch c.Param("identity") {
		case "key":
			c.Set(ContextUserID, "user")
			c.Set(ContextAuthMethod, "apikey")
			c.Set("apiKeyID", "key")
			c.Set("apiKeyRateLimit", 2)
		case "jwt":
			c.Set(ContextUserID, "user")
			c.Set(ContextAuthMethod, "jwt")
		}
	}, RateLimit(limiter))
	r.GET("/:identity", func(c *gin.Context) { c.Status(http.StatusOK) })
	for _, tc := range []struct {
		path     string
		capacity int
	}{
		{"/anon", DefaultAnonymousRateLimit}, {"/key", 2}, {"/jwt", DefaultJWTRateLimit},
	} {
		for i := 0; i <= tc.capacity; i++ {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.RemoteAddr = "192.0.2.2:1234"
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			want := http.StatusOK
			if i == tc.capacity {
				want = http.StatusTooManyRequests
			}
			if w.Code != want {
				t.Fatalf("%s request %d returned %d, want %d", tc.path, i+1, w.Code, want)
			}
		}
	}
}
