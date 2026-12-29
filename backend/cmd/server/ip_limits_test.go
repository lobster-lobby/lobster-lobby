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
