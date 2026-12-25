package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestRequestIDMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("GeneratesIDWhenAbsent", func(t *testing.T) {
		r := gin.New()
		r.Use(RequestID())
		var ctxID, stdCtxID string
		r.GET("/ping", func(c *gin.Context) {
			ctxID = GetRequestID(c)
			stdCtxID = RequestIDFromContext(c.Request.Context())
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		headerID := w.Header().Get(HeaderRequestID)
		if len(headerID) != 32 {
			t.Fatalf("expected 32-char hex request ID, got %q", headerID)
		}
		if ctxID != headerID || stdCtxID != headerID {
			t.Fatalf("context IDs (%q, %q) did not match header %q", ctxID, stdCtxID, headerID)
		}
	})

	t.Run("PreservesValidIncomingID", func(t *testing.T) {
		r := gin.New()
		r.Use(RequestID())
		r.GET("/ping", func(c *gin.Context) {
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.Header.Set(HeaderRequestID, "req-abc-123")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if got := w.Header().Get(HeaderRequestID); got != "req-abc-123" {
			t.Fatalf("expected preserved ID %q, got %q", "req-abc-123", got)
		}
	})

	t.Run("RejectsInvalidIncomingID", func(t *testing.T) {
		r := gin.New()
		r.Use(RequestID())
		r.GET("/ping", func(c *gin.Context) {
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.Header.Set(HeaderRequestID, "bad\r\nid")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		got := w.Header().Get(HeaderRequestID)
		if got == "" || strings.ContainsAny(got, "\r\n") {
			t.Fatalf("expected sanitized generated ID, got %q", got)
		}
	})

	t.Run("LogsRequestIDOnAccessLog", func(t *testing.T) {
		core, recorded := observer.New(zap.InfoLevel)
		logger := zap.New(core)

		r := gin.New()
		r.Use(RequestID())
		r.Use(Logger(logger))
		r.GET("/items", func(c *gin.Context) {
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/items", nil)
		req.Header.Set(HeaderRequestID, "trace-xyz-42")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if recorded.Len() != 1 {
			t.Fatalf("expected 1 log entry, got %d", recorded.Len())
		}
		fields := recorded.All()[0].ContextMap()
		if fields["request_id"] != "trace-xyz-42" {
			t.Fatalf("expected logged request_id=%q, got %v", "trace-xyz-42", fields["request_id"])
		}
	})
}

func TestStandardizedAPIErrorResponses(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("WriteErrorIncludesCodeAndRequestID", func(t *testing.T) {
		r := gin.New()
		r.Use(RequestID())
		r.GET("/fail", func(c *gin.Context) {
			WriteError(c, http.StatusNotFound, "policy not found")
		})

		req := httptest.NewRequest(http.MethodGet, "/fail", nil)
		req.Header.Set(HeaderRequestID, "err-req-1")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", w.Code)
		}
		var body APIError
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("failed to decode JSON: %v", err)
		}
		if body.Error != "policy not found" || body.Code != ErrCodeNotFound || body.RequestID != "err-req-1" {
			t.Fatalf("unexpected error body: %+v", body)
		}
	})

	t.Run("RateLimitMiddlewareReturnsStandardErrorShape", func(t *testing.T) {
		rl := NewRateLimiter()
		// Exhaust the bucket for jwt:user-1
		for i := 0; i < DefaultJWTRateLimit; i++ {
			rl.Allow("jwt:user-1", DefaultJWTRateLimit)
		}

		r := gin.New()
		r.Use(RequestID())
		r.Use(func(c *gin.Context) {
			c.Set(ContextUserID, "user-1")
			c.Set(ContextAuthMethod, "jwt")
			c.Next()
		})
		r.Use(RateLimit(rl))
		r.GET("/limited", func(c *gin.Context) {
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/limited", nil)
		req.Header.Set(HeaderRequestID, "rate-req-9")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("expected 429, got %d", w.Code)
		}
		var body APIError
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("failed to decode JSON: %v", err)
		}
		if body.Error != "rate limit exceeded" || body.Code != ErrCodeRateLimited || body.RequestID != "rate-req-9" || body.RetryAfter == "" {
			t.Fatalf("unexpected rate limit body: %+v", body)
		}
	})
}
