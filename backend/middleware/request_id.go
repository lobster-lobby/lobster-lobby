package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

const (
	// HeaderRequestID is the HTTP header carrying the correlation ID for a request.
	HeaderRequestID = "X-Request-ID"
	// ContextRequestID is the Gin context key storing the request ID.
	ContextRequestID = "requestId"

	maxRequestIDLen = 128
)

type requestIDContextKey struct{}

// RequestID preserves a valid incoming X-Request-ID header or generates a new random hex ID,
// attaches it to the response header, Gin context, and request context.Context.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := sanitizeRequestID(c.GetHeader(HeaderRequestID))
		if id == "" {
			id = generateRequestID()
		}

		c.Set(ContextRequestID, id)
		c.Request = c.Request.WithContext(WithRequestID(c.Request.Context(), id))
		c.Header(HeaderRequestID, id)

		c.Next()
	}
}

// GetRequestID returns the request ID from Gin context or request context.
func GetRequestID(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if v, ok := c.Get(ContextRequestID); ok {
		if id, ok := v.(string); ok && id != "" {
			return id
		}
	}
	if c.Request != nil {
		if id := RequestIDFromContext(c.Request.Context()); id != "" {
			return id
		}
	}
	return ""
}

// WithRequestID stores a request ID on a standard context.Context.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDContextKey{}, id)
}

// RequestIDFromContext extracts the request ID from a standard context.Context.
func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(requestIDContextKey{}).(string)
	return id
}

// LoggerWithRequestID returns a zap logger annotated with the current request_id field.
func LoggerWithRequestID(logger *zap.Logger, c *gin.Context) *zap.Logger {
	if logger == nil {
		return zap.NewNop()
	}
	if id := GetRequestID(c); id != "" {
		return logger.With(zap.String("request_id", id))
	}
	return logger
}

func generateRequestID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// Fallback should never happen with crypto/rand on Linux, but keep non-empty.
		return "00000000000000000000000000000000"
	}
	return hex.EncodeToString(buf[:])
}

func sanitizeRequestID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxRequestIDLen {
		return ""
	}
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if ch < 0x21 || ch > 0x7e {
			return ""
		}
	}
	return trimmed
}
