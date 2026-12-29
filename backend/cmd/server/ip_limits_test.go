package main

import (
	"testing"

	"github.com/lobster-lobby/lobster-lobby/config"
	"go.uber.org/zap"
)

func TestClientRefreshIndependent(t *testing.T) {
	r := limitRouter(t)
	for range 10 {
		checkRequest(t, r, "POST", "/api/auth/login", "", 400)
	}
	checkRequest(t, r, "POST", "/api/auth/register", "", 429)
	for range 30 {
		checkRequest(t, r, "POST", "/api/auth/refresh", "", 401)
	}
	checkRequest(t, r, "POST", "/api/auth/refresh", "", 429)
}

func TestClientIPv6Grouping(t *testing.T) {
	r := limitRouter(t, "192.0.2.1")
	for range 60 {
		checkRequest(t, r, "GET", "/api/health", "2001:db8::1", 200)
	}
	checkRequest(t, r, "GET", "/api/health", "2001:db8:0:1::2", 200)
	checkRequest(t, r, "GET", "/api/health", "2001:db8::2", 429)
}

func TestClientProxyRange(t *testing.T) {
	for _, v := range []string{"0.0.0.0/0", "::/0", "::ffff:0.0.0.0/96"} {
		t.Run(v, func(t *testing.T) {
			if _, err := newRouter(&config.Config{Env: "test", TrustedProxies: []string{v}}, &appDeps{}, zap.NewNop()); err == nil {
				t.Error("expected rejection")
			}
		})
	}
}

func TestCombinedProxyRanges(t *testing.T) {
	for _, tc := range []struct {
		name    string
		proxies []string
		reject  bool
	}{
		{"halves", []string{"0.0.0.0/1", "128.0.0.0/1"}, true},
		{"IPv6", []string{"c000::/2", "::/1", "8000::/2"}, true},
		{"overlap", []string{"192.0.2.1", "128.0.0.0/1", "0.0.0.0/2", "64.0.0.0/2"}, true},
		{"mapped", []string{"::ffff:0.0.0.0/97", "128.0.0.0/1"}, true},
		{"gap", []string{"0.0.0.0/1", "0.0.0.0/1", "192.0.0.0/2"}, false},
		{"mixed families", []string{"::/1", "128.0.0.0/1"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newRouter(&config.Config{Env: "test", TrustedProxies: tc.proxies}, &appDeps{}, zap.NewNop())
			if (err != nil) != tc.reject {
				t.Fatalf("reject=%t, got %v", tc.reject, err)
			}
		})
	}
}
