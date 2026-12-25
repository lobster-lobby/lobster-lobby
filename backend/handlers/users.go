package handlers

import (
	"context"
	"net/http"
	"net/mail"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
)

// UserStore abstracts user persistence for UserHandler testability.
type UserStore interface {
	FindByUsername(ctx context.Context, username string) (*models.User, error)
	FindByEmail(ctx context.Context, email string) (*models.User, error)
	FindByID(ctx context.Context, id bson.ObjectID) (*models.User, error)
	Update(ctx context.Context, id bson.ObjectID, username, email, displayName, bio string) error
	UpdatePassword(ctx context.Context, id bson.ObjectID, newPasswordHash string) error
	Delete(ctx context.Context, id bson.ObjectID) error
}

type UserHandler struct {
	users    UserStore
	activity *repository.ActivityRepository
}

func NewUserHandler(users UserStore, activity *repository.ActivityRepository) *UserHandler {
	return &UserHandler{users: users, activity: activity}
}

func (h *UserHandler) GetProfile(c *gin.Context) {
	username := c.Param("username")
	if username == "" {
		respondError(c, http.StatusBadRequest, "username required")
		return
	}

	user, err := h.users.FindByUsername(c, username)
	if err != nil {
		reqLog(c, zap.L()).Error("failed to fetch user profile", zap.String("username", username), zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to fetch user")
		return
	}
	if user == nil {
		respondError(c, http.StatusNotFound, "user not found")
		return
	}

	bookmarkCount := 0
	if user.Bookmarks != nil {
		bookmarkCount = len(user.Bookmarks)
	}
	// Profile activity stats are best-effort; zero-valued stats are acceptable if lookup fails.
	stats, statsErr := h.activity.GetUserStats(c, user.ID, bookmarkCount)
	if statsErr != nil {
		reqLog(c, zap.L()).Warn("failed to load user profile stats", zap.String("userId", user.ID.Hex()), zap.Error(statsErr))
	}

	// Check if the requester is viewing their own profile
	isOwnProfile := false
	if userIDStr, exists := c.Get(middleware.ContextUserID); exists {
		if userID, err := bson.ObjectIDFromHex(userIDStr.(string)); err == nil {
			isOwnProfile = userID == user.ID
		}
	}

	// Public profile response - hide email unless viewing own profile
	response := gin.H{
		"id":           user.ID,
		"username":     user.Username,
		"displayName":  user.DisplayName,
		"bio":          user.Bio,
		"type":         user.Type,
		"role":         user.Role,
		"reputation":   user.Reputation,
		"createdAt":    user.CreatedAt,
		"stats":        stats,
		"isOwnProfile": isOwnProfile,
	}

	if isOwnProfile {
		response["email"] = user.Email
	}

	c.JSON(http.StatusOK, response)
}

func (h *UserHandler) UpdateProfile(c *gin.Context) {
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

	var req struct {
		Username    string `json:"username"`
		Email       string `json:"email"`
		DisplayName string `json:"displayName"`
		Bio         string `json:"bio"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	// Get current user
	currentUser, err := h.users.FindByID(c, userID)
	if err != nil || currentUser == nil {
		respondError(c, http.StatusNotFound, "user not found")
		return
	}

	// Validate username if changed
	if req.Username != "" && req.Username != currentUser.Username {
		if !usernameRe.MatchString(req.Username) {
			respondError(c, http.StatusBadRequest, "username must be 3-30 alphanumeric/underscore chars")
			return
		}
		// Check if username is taken
		existing, err := h.users.FindByUsername(c, req.Username)
		if err != nil {
			reqLog(c, zap.L()).Error("failed to verify username availability", zap.Error(err))
			respondError(c, http.StatusInternalServerError, "failed to verify username availability")
			return
		}
		if existing != nil {
			respondError(c, http.StatusConflict, "username already taken")
			return
		}
	}

	// Validate email if changed
	if req.Email != "" && req.Email != currentUser.Email {
		if _, err := mail.ParseAddress(req.Email); err != nil {
			respondError(c, http.StatusBadRequest, "valid email required")
			return
		}
		// Check if email is taken
		existing, err := h.users.FindByEmail(c, req.Email)
		if err != nil {
			reqLog(c, zap.L()).Error("failed to verify email availability", zap.Error(err))
			respondError(c, http.StatusInternalServerError, "failed to verify email availability")
			return
		}
		if existing != nil {
			respondError(c, http.StatusConflict, "email already registered")
			return
		}
	}

	// Use current values if not provided
	username := req.Username
	if username == "" {
		username = currentUser.Username
	}
	email := req.Email
	if email == "" {
		email = currentUser.Email
	}
	displayName := req.DisplayName
	if displayName == "" {
		displayName = currentUser.DisplayName
	}

	if err := h.users.Update(c, userID, username, email, displayName, req.Bio); err != nil {
		reqLog(c, zap.L()).Error("failed to update user profile", zap.String("userId", userID.Hex()), safeLogError(err))
		respondError(c, http.StatusInternalServerError, "failed to update profile")
		return
	}

	// Fetch updated user
	updatedUser, err := h.users.FindByID(c, userID)
	if err != nil {
		reqLog(c, zap.L()).Error("failed to load updated user profile", zap.String("userId", userID.Hex()), zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to load updated profile")
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": updatedUser})
}

func (h *UserHandler) ChangePassword(c *gin.Context) {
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

	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if req.CurrentPassword == "" || req.NewPassword == "" {
		respondError(c, http.StatusBadRequest, "current and new password required")
		return
	}

	if len(req.NewPassword) < 8 {
		respondError(c, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}

	// Get current user
	user, err := h.users.FindByID(c, userID)
	if err != nil || user == nil {
		respondError(c, http.StatusNotFound, "user not found")
		return
	}

	// Verify current password
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.CurrentPassword)) != nil {
		respondError(c, http.StatusUnauthorized, "current password is incorrect")
		return
	}

	// Hash new password
	hash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), 12)
	if err != nil {
		reqLog(c, zap.L()).Error("failed to hash new password", zap.String("userId", userID.Hex()), zap.Error(err))
		respondError(c, http.StatusInternalServerError, "internal error")
		return
	}

	if err := h.users.UpdatePassword(c, userID, string(hash)); err != nil {
		reqLog(c, zap.L()).Error("failed to update password", zap.String("userId", userID.Hex()), zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to update password")
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "password updated successfully"})
}

func (h *UserHandler) DeleteAccount(c *gin.Context) {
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

	var req struct {
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if req.Password == "" {
		respondError(c, http.StatusBadRequest, "password required for account deletion")
		return
	}

	// Get current user
	user, err := h.users.FindByID(c, userID)
	if err != nil || user == nil {
		respondError(c, http.StatusNotFound, "user not found")
		return
	}

	// Verify password
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)) != nil {
		respondError(c, http.StatusUnauthorized, "password is incorrect")
		return
	}

	if err := h.users.Delete(c, userID); err != nil {
		reqLog(c, zap.L()).Error("failed to delete user account", zap.String("userId", userID.Hex()), zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to delete account")
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "account deleted successfully"})
}
