package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/config"
	"github.com/lobster-lobby/lobster-lobby/migrations"
	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
	"github.com/lobster-lobby/lobster-lobby/services"
)

func main() {
	// .env is optional in containerized/CI environments where env vars are injected directly.
	envErr := godotenv.Load()

	logger := newLogger(os.Getenv("ENV"))
	zap.ReplaceGlobals(logger)
	// Flush buffered logs on exit; Sync returns EINVAL/ENOTTY on stdout/stderr in some environments.
	defer func() {
		if err := logger.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOTTY) {
			fmt.Fprintf(os.Stderr, "logger sync failed: %v\n", err)
		}
	}()
	if envErr != nil && !errors.Is(envErr, os.ErrNotExist) {
		logger.Warn("failed to load .env file", zap.Error(envErr))
	}

	cfg, err := config.Load()
	if err != nil {
		logger.Fatal("invalid configuration", zap.Error(err))
	}

	warnIfProxyUnset(cfg, logger)

	mongo, err := repository.Connect(cfg.MongoDBURI, cfg.MongoDBDatabase)
	if err != nil {
		logger.Fatal("failed to connect to MongoDB", zap.Error(err))
	}
	defer mongo.Disconnect()

	bgCtx := context.Background()
	applied, err := migrations.NewRunner(mongo.Database, migrations.All(), logger).Run(bgCtx)
	if err != nil {
		logger.Fatal("failed to run database migrations", zap.Error(err))
	}
	if len(applied) > 0 {
		logger.Info("applied database migrations", zap.Strings("versions", applied))
	}

	deps := initApp(bgCtx, cfg, mongo, logger)
	if cfg.RebuildIndex {
		startSearchIndexRebuild(deps.policyRepo, deps.searchSvc, logger)
	}

	r, err := newRouter(cfg, deps, logger)
	if err != nil {
		logger.Fatal("invalid TRUSTED_PROXIES configuration", zap.Error(err))
	}
	runServer(cfg.Port, r, logger)
}

func newLogger(env string) *zap.Logger {
	if env == "development" {
		if l, err := zap.NewDevelopment(); err == nil {
			return l
		}
	}
	l, err := zap.NewProduction()
	if err != nil {
		return zap.NewNop()
	}
	return l
}

func startSearchIndexRebuild(policyRepo *repository.PolicyRepository, searchSvc *services.SearchService, logger *zap.Logger) {
	go func() {
		ctx := context.Background()
		policies, _, err := policyRepo.List(ctx, repository.PolicyListOpts{Page: 1, PerPage: 10000, Sort: "hot"})
		if err != nil {
			logger.Warn("failed to load policies for index rebuild", zap.Error(err))
			return
		}
		ptrs := make([]*models.Policy, len(policies))
		for i := range policies {
			ptrs[i] = &policies[i]
		}
		if err := searchSvc.BulkIndex(ctx, ptrs); err != nil {
			logger.Warn("failed to bulk index policies", zap.Error(err))
			return
		}
		logger.Info("search index rebuilt", zap.Int("count", len(policies)))
	}()
}

func runServer(port string, handler http.Handler, logger *zap.Logger) {
	srv := &http.Server{
		Addr:    ":" + port,
		Handler: handler,
	}

	go func() {
		logger.Info("server starting", zap.String("port", port))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Fatal("server failed", zap.Error(err))
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("shutting down server")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Fatal("server forced to shutdown", zap.Error(err))
	}
	logger.Info("server stopped")
}

func warnIfProxyUnset(cfg *config.Config, logger *zap.Logger) {
	if len(cfg.TrustedProxies) == 0 && (cfg.Env == "production" || cfg.Env == "staging") {
		logger.Warn("TRUSTED_PROXIES is empty. Behind a reverse proxy, visitors share the proxy's request limits.")
	}
}
