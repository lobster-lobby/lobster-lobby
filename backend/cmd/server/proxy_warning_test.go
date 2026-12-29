package main

import (
	"testing"

	"github.com/lobster-lobby/lobster-lobby/config"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestProxyWarning(t *testing.T) {
	for _, tt := range []struct {
		env     string
		proxies []string
		want    int
	}{
		{"production", nil, 1},
		{"staging", nil, 1},
		{"development", nil, 0},
		{"production", []string{"192.0.2.1"}, 0},
	} {
		core, logs := observer.New(zap.WarnLevel)
		warnIfProxyUnset(&config.Config{Env: tt.env, TrustedProxies: tt.proxies}, zap.New(core))
		if logs.Len() != tt.want {
			t.Errorf("%s got %d warnings, want %d", tt.env, logs.Len(), tt.want)
		}
	}
}
