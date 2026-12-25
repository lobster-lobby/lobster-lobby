package handlers

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
	"github.com/lobster-lobby/lobster-lobby/services"
)

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9_]{3,30}$`)

const refreshCookieName = "refresh_token"

// AuthUserStore abstracts user persistence for AuthHandler testability.
type AuthUserStore interface {
	FindByUsername(ctx context.Context, username string) (*models.User, error)
	FindByEmail(ctx context.Context, email string) (*models.User, error)
	FindByID(ctx context.Context, id bson.ObjectID) (*models.User, error)
	Create(ctx context.Context, user *models.User) error
	UpdateLastLogin(ctx context.Context, id bson.ObjectID) error
}

// RefreshTokenStore abstracts refresh token persistence for AuthHandler testability.
type RefreshTokenStore interface {
	Create(ctx context.Context, rt *repository.RefreshToken) error
	FindByToken(ctx context.Context, token string) (*repository.RefreshToken, error)
	DeleteByToken(ctx context.Context, token string) error
}

type AuthHandler struct {
	users        AuthUserStore
	tokens       RefreshTokenStore
	jwtSvc       *services.JWTService
	logger       *zap.Logger
	secureCookie bool
}

func NewAuthHandler(users AuthUserStore, tokens RefreshTokenStore, jwtSvc *services.JWTService, env string) *AuthHandler {
	return &AuthHandler{users: users, tokens: tokens, jwtSvc: jwtSvc, secureCookie: env == "production"}
}

func (h *AuthHandler) log(c *gin.Context) *zap.Logger {
	l := h.logger
	if l == nil {
		l = zap.L()
	}
	return reqLog(c, l)
}

func (h *AuthHandler) Register(c *gin.Context) {
	var req struct {
		Username    string `json:"username"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		Type        string `json:"type"`
		DisplayName string `json:"displayName"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if !usernameRe.MatchString(req.Username) {
		respondError(c, http.StatusBadRequest, "username must be 3-30 alphanumeric/underscore chars")
		return
	}

	if req.Type == "" {
		req.Type = "human"
	}
	if req.Type != "human" && req.Type != "agent" {
		respondError(c, http.StatusBadRequest, "type must be human or agent")
		return
	}

	if req.Type == "human" && (req.Email == "" || !strings.Contains(req.Email, "@")) {
		respondError(c, http.StatusBadRequest, "valid email required for human accounts")
		return
	}

	if len(req.Password) < 8 {
		respondError(c, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}

	existing, err := h.users.FindByUsername(c, req.Username)
	if err != nil {
		h.log(c).Error("failed to check existing username", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "internal error")
		return
	}
	if existing != nil {
		respondError(c, http.StatusConflict, "username already taken")
		return
	}
	if req.Email != "" {
		existingEmail, err := h.users.FindByEmail(c, req.Email)
		if err != nil {
			h.log(c).Error("failed to check existing email", zap.Error(err))
			respondError(c, http.StatusInternalServerError, "internal error")
			return
		}
		if existingEmail != nil {
			respondError(c, http.StatusConflict, "email already registered")
			return
		}
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), 12)
	if err != nil {
		h.log(c).Error("failed to hash password during registration", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "internal error")
		return
	}

	displayName := req.DisplayName
	if displayName == "" {
		displayName = req.Username
	}

	user := &models.User{
		Username:          req.Username,
		Email:             req.Email,
		PasswordHash:      string(hash),
		Type:              req.Type,
		Verified:          false,
		VerificationLevel: "none",
		DisplayName:       displayName,
		Reputation:        models.ReputationScore{Score: 0, Contributions: 0, Tier: "new"},
		Bookmarks:         []bson.ObjectID{},
	}

	if err := h.users.Create(c, user); err != nil {
		h.log(c).Error("failed to create user", safeLogError(err))
		respondError(c, http.StatusInternalServerError, "failed to create user")
		return
	}

	access, err := h.issueTokenPair(c, user)
	if err != nil {
		h.log(c).Error("failed to issue tokens after registration", safeLogError(err))
		respondError(c, http.StatusInternalServerError, "failed to issue tokens")
		return
	}

	c.JSON(http.StatusCreated, gin.H{"user": user, "token": access})
}

func (h *AuthHandler) Login(c *gin.Context) {
	var req struct {
		Identifier string `json:"identifier"`
		Email      string `json:"email"`
		Username   string `json:"username"`
		Password   string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	// Normalise: prefer the combined "identifier" field, fall back to explicit fields.
	// We treat the identifier as an email when it contains "@" — a lightweight heuristic
	// that avoids a round-trip DB look-up while covering all realistic login inputs
	// (usernames are restricted to alphanumeric + underscore and cannot contain "@").
	email := req.Email
	username := req.Username
	if req.Identifier != "" {
		if strings.Contains(req.Identifier, "@") {
			email = req.Identifier
		} else {
			username = req.Identifier
		}
	}

	var user *models.User
	var findErr error
	if email != "" {
		user, findErr = h.users.FindByEmail(c, email)
	} else if username != "" {
		user, findErr = h.users.FindByUsername(c, username)
	} else {
		respondError(c, http.StatusBadRequest, "email or username required")
		return
	}
	if findErr != nil {
		h.log(c).Error("failed to look up user during login", zap.Error(findErr))
		respondError(c, http.StatusInternalServerError, "internal error")
		return
	}

	if user == nil || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)) != nil {
		respondError(c, http.StatusUnauthorized, "invalid credentials")
		return
	}

	if err := h.users.UpdateLastLogin(c, user.ID); err != nil {
		h.log(c).Warn("failed to update last login timestamp", zap.String("userId", user.ID.Hex()), zap.Error(err))
	}

	access, err := h.issueTokenPair(c, user)
	if err != nil {
		h.log(c).Error("failed to issue tokens after login", safeLogError(err))
		respondError(c, http.StatusInternalServerError, "failed to issue tokens")
		return
	}

	c.JSON(http.StatusOK, gin.H{"user": user, "token": access})
}

func (h *AuthHandler) Refresh(c *gin.Context) {
	tokenVal, err := c.Cookie(refreshCookieName)
	if err != nil || tokenVal == "" {
		respondError(c, http.StatusUnauthorized, "no refresh token")
		return
	}

	rt, err := h.tokens.FindByToken(c, tokenVal)
	if err != nil || rt == nil {
		respondError(c, http.StatusUnauthorized, "invalid refresh token")
		return
	}

	if !rt.ExpiresAt.IsZero() && rt.ExpiresAt.Before(time.Now()) {
		if err := h.tokens.DeleteByToken(c, tokenVal); err != nil {
			h.log(c).Warn("failed to delete expired refresh token", zap.Error(err))
		}
		respondError(c, http.StatusUnauthorized, "refresh token expired")
		return
	}

	if err := h.tokens.DeleteByToken(c, tokenVal); err != nil {
		h.log(c).Error("failed to revoke refresh token during rotation", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to revoke refresh token")
		return
	}

	user, err := h.users.FindByID(c, rt.UserID)
	if err != nil || user == nil {
		respondError(c, http.StatusUnauthorized, "user not found")
		return
	}

	access, err := h.issueTokenPair(c, user)
	if err != nil {
		h.log(c).Error("failed to issue tokens during refresh", safeLogError(err))
		respondError(c, http.StatusInternalServerError, "failed to issue tokens")
		return
	}

	c.JSON(http.StatusOK, gin.H{"token": access})
}

func (h *AuthHandler) Logout(c *gin.Context) {
	tokenVal, err := c.Cookie(refreshCookieName)
	if err == nil && tokenVal != "" {
		if delErr := h.tokens.DeleteByToken(c, tokenVal); delErr != nil {
			h.log(c).Warn("failed to delete refresh token on logout", zap.Error(delErr))
		}
	}
	h.setRefreshCookie(c, "", -1)
	c.JSON(http.StatusOK, gin.H{"message": "logged out"})
}

func (h *AuthHandler) Me(c *gin.Context) {
	userIDStr, exists := c.Get(middleware.ContextUserID)
	if !exists {
		respondError(c, http.StatusUnauthorized, "unauthorized")
		return
	}

	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	user, err := h.users.FindByID(c, userID)
	if err != nil || user == nil {
		respondError(c, http.StatusNotFound, "user not found")
		return
	}

	c.JSON(http.StatusOK, gin.H{"user": user})
}

func (h *AuthHandler) issueTokenPair(c *gin.Context, user *models.User) (string, error) {
	access, err := h.jwtSvc.GenerateAccessToken(user.ID.Hex(), user.Type, user.Role, user.Username, user.Email)
	if err != nil {
		return "", err
	}

	refresh, expiresAt, err := h.jwtSvc.GenerateRefreshToken()
	if err != nil {
		return "", err
	}

	rt := &repository.RefreshToken{
		Token:     refresh,
		UserID:    user.ID,
		ExpiresAt: expiresAt,
	}
	if err := h.tokens.Create(c, rt); err != nil {
		return "", err
	}

	maxAge := int(time.Until(expiresAt).Seconds())
	// Scope the refresh-token cookie to /api/auth so it is never sent with
	// regular API calls — this limits the attack surface if XSS occurs.
	// The token-refresh and logout endpoints both live under this path, so
	// restricting the scope does not break any legitimate flow.
	h.setRefreshCookie(c, refresh, maxAge)

	return access, nil
}

func (h *AuthHandler) setRefreshCookie(c *gin.Context, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     refreshCookieName,
		Value:    value,
		Path:     "/api/auth",
		MaxAge:   maxAge,
		Secure:   h.secureCookie,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}
