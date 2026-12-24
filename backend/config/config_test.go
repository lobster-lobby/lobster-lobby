package config

import (
	"strings"
	"testing"
)

func testJWTSecret(length int) string {
	return strings.Repeat("x", length)
}

func TestLoad_JWTSecretValidation(t *testing.T) {
	t.Run("empty JWT_SECRET rejected", func(t *testing.T) {
		t.Setenv("ENV", "development")
		t.Setenv("JWT_SECRET", "")
		t.Setenv("CORS_ORIGINS", "http://localhost:5173")

		if _, err := Load(); err == nil {
			t.Fatal("expected error for empty JWT_SECRET")
		}
	})

	t.Run("short JWT_SECRET rejected", func(t *testing.T) {
		t.Setenv("ENV", "development")
		t.Setenv("JWT_SECRET", testJWTSecret(MinJWTSecretLength-1))
		t.Setenv("CORS_ORIGINS", "http://localhost:5173")

		if _, err := Load(); err == nil {
			t.Fatal("expected error for 31-byte JWT_SECRET")
		}
	})

	t.Run("32-byte JWT_SECRET accepted", func(t *testing.T) {
		t.Setenv("ENV", "development")
		t.Setenv("JWT_SECRET", testJWTSecret(MinJWTSecretLength))
		t.Setenv("CORS_ORIGINS", "http://localhost:5173")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(cfg.JWTSecret) != MinJWTSecretLength {
			t.Errorf("expected secret length %d, got %d", MinJWTSecretLength, len(cfg.JWTSecret))
		}
	})
}

func TestLoad_EnvValidation(t *testing.T) {
	t.Run("unset ENV rejected with no silent development default", func(t *testing.T) {
		t.Setenv("ENV", "")
		t.Setenv("JWT_SECRET", testJWTSecret(MinJWTSecretLength))
		t.Setenv("CORS_ORIGINS", "https://example.com")

		if _, err := Load(); err == nil {
			t.Fatal("expected error when ENV is unset")
		}
	})

	t.Run("unknown ENV rejected", func(t *testing.T) {
		t.Setenv("ENV", "prod-typo")
		t.Setenv("JWT_SECRET", testJWTSecret(MinJWTSecretLength))
		t.Setenv("CORS_ORIGINS", "https://example.com")

		if _, err := Load(); err == nil {
			t.Fatal("expected error for invalid ENV value")
		}
	})
}

func TestLoad_CORSOriginsValidation(t *testing.T) {
	t.Run("missing CORS_ORIGINS rejected in production", func(t *testing.T) {
		t.Setenv("ENV", "production")
		t.Setenv("JWT_SECRET", testJWTSecret(MinJWTSecretLength))
		t.Setenv("CORS_ORIGINS", "")

		if _, err := Load(); err == nil {
			t.Fatal("expected error for missing CORS_ORIGINS in production")
		}
	})

	t.Run("whitespace-only CORS_ORIGINS rejected in staging", func(t *testing.T) {
		t.Setenv("ENV", "staging")
		t.Setenv("JWT_SECRET", testJWTSecret(MinJWTSecretLength))
		t.Setenv("CORS_ORIGINS", " , ")

		if _, err := Load(); err == nil {
			t.Fatal("expected error for empty CORS_ORIGINS in staging")
		}
	})

	t.Run("explicit CORS_ORIGINS accepted in production", func(t *testing.T) {
		t.Setenv("ENV", "production")
		t.Setenv("JWT_SECRET", testJWTSecret(MinJWTSecretLength))
		t.Setenv("CORS_ORIGINS", "https://lobsterlobby.ai")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.CORSOrigins != "https://lobsterlobby.ai" {
			t.Errorf("unexpected CORSOrigins: %q", cfg.CORSOrigins)
		}
	})

	t.Run("development defaults CORS_ORIGINS to localhost", func(t *testing.T) {
		t.Setenv("ENV", "development")
		t.Setenv("JWT_SECRET", testJWTSecret(MinJWTSecretLength))
		t.Setenv("CORS_ORIGINS", "")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.CORSOrigins != "http://localhost:5173" {
			t.Errorf("expected default dev CORS origin, got %q", cfg.CORSOrigins)
		}
	})
}
