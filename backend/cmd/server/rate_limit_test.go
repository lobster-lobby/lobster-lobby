package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/config"
	"github.com/lobster-lobby/lobster-lobby/handlers"
	"github.com/lobster-lobby/lobster-lobby/middleware"
)

func limitRouter(t *testing.T, proxies ...string) http.Handler {
	t.Helper()
	d := &appDeps{rateLimiter: middleware.NewRateLimiter(), auth: handlers.NewAuthHandler(nil, nil, nil, "test")}
	r, err := newRouter(&config.Config{Env: "test", TrustedProxies: proxies}, d, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func checkRequest(t *testing.T, r http.Handler, method, path, client string, want int) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = "192.0.2.1:1234"
	req.Header.Set("X-Forwarded-For", client)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s returned %d, want %d", path, w.Code, want)
	}
	if want == http.StatusTooManyRequests {
		var body middleware.APIError
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Code != middleware.ErrCodeRateLimited || body.RequestID == "" || body.RetryAfter == "" || body.RetryAfter != w.Header().Get("Retry-After") {
			t.Fatalf("invalid rate limit response: %s", w.Body)
		}
	}
}

func TestAuthIPLimits(t *testing.T) {
	for _, tc := range []struct {
		path   string
		status int
	}{
		{"/api/auth/login", 400}, {"/api/auth/register", 400}, {"/api/auth/refresh", 401},
	} {
		t.Run(tc.path, func(t *testing.T) {
			r := limitRouter(t, "192.0.2.1")
			for range middleware.DefaultAuthRateLimit {
				checkRequest(t, r, "POST", tc.path, "198.51.100.1", tc.status)
			}
			checkRequest(t, r, "POST", tc.path, "198.51.100.1", 429)
			checkRequest(t, r, "POST", "/api/auth/login", "198.51.100.1", 429)
			checkRequest(t, r, "POST", tc.path, "198.51.100.2", tc.status)
			checkRequest(t, r, "GET", "/api/health", "198.51.100.1", 200)
		})
	}
}

func TestAnonymousIPLimits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		proxies []string
		second  int
	}{
		{"default", nil, 429}, {"trusted", []string{"192.0.2.0/24"}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := limitRouter(t, tc.proxies...)
			for range middleware.DefaultAnonymousRateLimit {
				checkRequest(t, r, "GET", "/api/health", "198.51.100.1", 200)
			}
			checkRequest(t, r, "GET", "/api/health", "198.51.100.1", 429)
			checkRequest(t, r, "GET", "/api/search", "198.51.100.1", 429)
			checkRequest(t, r, "GET", "/api/health", "198.51.100.2", tc.second)
		})
	}
}

func TestInvalidTrustedProxy(t *testing.T) {
	if _, err := newRouter(&config.Config{TrustedProxies: []string{"invalid"}}, &appDeps{}, zap.NewNop()); err == nil {
		t.Fatal("invalid proxy accepted")
	}
}
