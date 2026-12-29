package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

const MinJWTSecretLength = 32

var validEnvs = map[string]bool{
	"development": true,
	"staging":     true,
	"production":  true,
	"test":        true,
}

type Config struct {
	TrustedProxies    []string
	Port              string
	MongoDBURI        string
	MongoDBDatabase   string
	JWTSecret         string
	CORSOrigins       string
	Env               string
	MeilisearchURL    string
	MeilisearchKey    string
	RebuildIndex      bool
	StaticDir         string
	GoogleCivicAPIKey string
}

func Load() (*Config, error) {
	env := strings.TrimSpace(os.Getenv("ENV"))
	if env == "" {
		return nil, errors.New("ENV must be set (allowed: development, staging, production, test)")
	}
	if !validEnvs[env] {
		return nil, fmt.Errorf("invalid ENV %q (allowed: development, staging, production, test)", env)
	}

	jwtSecret := os.Getenv("JWT_SECRET")
	if len(jwtSecret) < MinJWTSecretLength {
		return nil, fmt.Errorf("JWT_SECRET must be set and at least %d bytes long", MinJWTSecretLength)
	}

	corsOrigins := strings.TrimSpace(os.Getenv("CORS_ORIGINS"))
	if !hasConfiguredOrigin(corsOrigins) {
		if env == "development" || env == "test" {
			corsOrigins = "http://localhost:5173"
		} else {
			return nil, errors.New("CORS_ORIGINS must be set in non-development environments")
		}
	}

	var proxies []string
	for _, entry := range strings.Split(os.Getenv("TRUSTED_PROXIES"), ",") {
		if proxy := strings.TrimSpace(entry); proxy != "" {
			proxies = append(proxies, proxy)
		}
	}

	return &Config{
		TrustedProxies:    proxies,
		Port:              getEnv("PORT", "8090"),
		MongoDBURI:        getEnv("MONGODB_URI", "mongodb://localhost:27017"),
		MongoDBDatabase:   getEnv("MONGODB_DATABASE", "lobster_lobby"),
		JWTSecret:         jwtSecret,
		CORSOrigins:       corsOrigins,
		Env:               env,
		MeilisearchURL:    getEnv("MEILISEARCH_URL", "http://localhost:7700"),
		MeilisearchKey:    getEnv("MEILISEARCH_KEY", ""),
		RebuildIndex:      os.Getenv("REBUILD_SEARCH_INDEX") == "true",
		StaticDir:         getEnv("STATIC_DIR", ""),
		GoogleCivicAPIKey: getEnv("GOOGLE_CIVIC_API_KEY", ""),
	}, nil
}

func hasConfiguredOrigin(origins string) bool {
	for _, part := range strings.Split(origins, ",") {
		if strings.TrimSpace(part) != "" {
			return true
		}
	}
	return false
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
