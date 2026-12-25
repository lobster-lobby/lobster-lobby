package handlers

import (
	"github.com/gin-gonic/gin"

	"github.com/lobster-lobby/lobster-lobby/middleware"
)

// respondError writes a standardized JSON error payload containing error, code, and request_id.
func respondError(c *gin.Context, status int, message string) {
	middleware.WriteError(c, status, message)
}
