package handlers

import (
	"context"
	"strconv"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
)

// reqLog returns a request-scoped logger annotated with the request_id field when present.
func reqLog(c *gin.Context, logger *zap.Logger) *zap.Logger {
	return middleware.LoggerWithRequestID(logger, c)
}

// reqLogCtx returns a logger annotated with the request_id from ctx when present.
func reqLogCtx(ctx context.Context, logger *zap.Logger) *zap.Logger {
	if logger == nil {
		return zap.NewNop()
	}
	if id := middleware.RequestIDFromContext(ctx); id != "" {
		return logger.With(zap.String("request_id", id))
	}
	return logger
}

// parseQueryInt parses an integer query parameter, returning fallback if missing or invalid.
func parseQueryInt(c *gin.Context, key string, fallback int) int {
	raw := c.Query(key)
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return v
}
