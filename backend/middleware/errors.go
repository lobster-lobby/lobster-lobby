package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Standard machine-readable API error codes.
const (
	ErrCodeBadRequest         = "BAD_REQUEST"
	ErrCodeUnauthorized       = "UNAUTHORIZED"
	ErrCodeForbidden          = "FORBIDDEN"
	ErrCodeNotFound           = "NOT_FOUND"
	ErrCodeConflict           = "CONFLICT"
	ErrCodePayloadTooLarge    = "PAYLOAD_TOO_LARGE"
	ErrCodeValidation         = "VALIDATION_ERROR"
	ErrCodeRateLimited        = "RATE_LIMITED"
	ErrCodeInternal           = "INTERNAL_ERROR"
	ErrCodeServiceUnavailable = "SERVICE_UNAVAILABLE"
)

// APIError is the standardized JSON error payload returned by all API endpoints and middleware.
type APIError struct {
	Error      string `json:"error"`
	Code       string `json:"code"`
	RequestID  string `json:"request_id,omitempty"`
	RetryAfter string `json:"retryAfter,omitempty"`
}

// CodeForStatus maps an HTTP status code to a stable API error code.
func CodeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest:
		return ErrCodeBadRequest
	case http.StatusUnauthorized:
		return ErrCodeUnauthorized
	case http.StatusForbidden:
		return ErrCodeForbidden
	case http.StatusNotFound:
		return ErrCodeNotFound
	case http.StatusConflict:
		return ErrCodeConflict
	case http.StatusRequestEntityTooLarge:
		return ErrCodePayloadTooLarge
	case http.StatusUnprocessableEntity:
		return ErrCodeValidation
	case http.StatusTooManyRequests:
		return ErrCodeRateLimited
	case http.StatusServiceUnavailable:
		return ErrCodeServiceUnavailable
	default:
		if status >= 400 && status < 500 {
			return ErrCodeBadRequest
		}
		return ErrCodeInternal
	}
}

// WriteError writes a standardized JSON error response with a status-derived code and request ID.
func WriteError(c *gin.Context, status int, message string) {
	WriteErrorWithCode(c, status, CodeForStatus(status), message)
}

// WriteErrorWithCode writes a standardized JSON error response with an explicit error code.
func WriteErrorWithCode(c *gin.Context, status int, code, message string) {
	c.JSON(status, APIError{
		Error:     message,
		Code:      code,
		RequestID: GetRequestID(c),
	})
}

// AbortWithError aborts the Gin handler chain with a standardized JSON error response.
func AbortWithError(c *gin.Context, status int, message string) {
	AbortWithErrorCode(c, status, CodeForStatus(status), message)
}

// AbortWithErrorCode aborts the Gin handler chain with an explicit error code.
func AbortWithErrorCode(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, APIError{
		Error:     message,
		Code:      code,
		RequestID: GetRequestID(c),
	})
}
