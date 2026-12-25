package handlers

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
)

// DraftStore abstracts draft persistence for DraftsHandler testability.
type DraftStore interface {
	Create(ctx context.Context, draft *models.Draft) (*models.Draft, error)
	ListByPolicy(ctx context.Context, policyID bson.ObjectID, sort string) ([]models.Draft, error)
	GetByID(ctx context.Context, id bson.ObjectID) (*models.Draft, error)
	Update(ctx context.Context, id bson.ObjectID, title, content, category, status string) (*models.Draft, error)
	Archive(ctx context.Context, id bson.ObjectID) error
	ToggleEndorsement(ctx context.Context, draftID, userID bson.ObjectID) (bool, error)
	ListComments(ctx context.Context, draftID bson.ObjectID) ([]models.DraftComment, error)
	AddComment(ctx context.Context, comment *models.DraftComment) (*models.DraftComment, error)
}

type DraftsHandler struct {
	drafts DraftStore
	users  UserFinder
	logger *zap.Logger
}

func NewDraftsHandler(drafts DraftStore, users UserFinder, logger *zap.Logger) *DraftsHandler {
	return &DraftsHandler{drafts: drafts, users: users, logger: logger}
}

func (h *DraftsHandler) ListByPolicy(c *gin.Context) {
	policyID, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid policy id")
		return
	}

	sort := c.DefaultQuery("sort", "top")
	drafts, err := h.drafts.ListByPolicy(c, policyID, sort)
	if err != nil {
		reqLog(c, h.logger).Error("failed to list drafts", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to list drafts")
		return
	}

	c.JSON(http.StatusOK, gin.H{"drafts": drafts})
}

func (h *DraftsHandler) Create(c *gin.Context) {
	policyID, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid policy id")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	var req struct {
		Title    string `json:"title"`
		Content  string `json:"content"`
		Category string `json:"category"`
		Status   string `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if req.Title == "" {
		respondError(c, http.StatusBadRequest, "title is required")
		return
	}
	if len(req.Title) > 200 {
		respondError(c, http.StatusBadRequest, "title exceeds 200 characters")
		return
	}
	if req.Content == "" {
		respondError(c, http.StatusBadRequest, "content is required")
		return
	}
	if len(req.Content) > 50000 {
		respondError(c, http.StatusBadRequest, "content exceeds 50000 characters")
		return
	}

	validCategories := map[string]bool{"amendment": true, "talking-point": true, "position-statement": true, "full-text": true}
	if req.Category != "" && !validCategories[req.Category] {
		respondError(c, http.StatusBadRequest, "category must be one of: amendment, talking-point, position-statement, full-text")
		return
	}

	authorName := ""
	if user, err := h.users.FindByID(c, userID); err == nil && user != nil {
		authorName = user.Username
	}

	status := req.Status
	if status == "" {
		status = "draft"
	}
	if status != "draft" && status != "published" {
		respondError(c, http.StatusBadRequest, "status must be 'draft' or 'published'")
		return
	}

	draft := &models.Draft{
		PolicyID:   policyID,
		AuthorID:   userID,
		AuthorName: authorName,
		Title:      req.Title,
		Content:    req.Content,
		Category:   req.Category,
		Status:     status,
	}

	created, err := h.drafts.Create(c, draft)
	if err != nil {
		reqLog(c, h.logger).Error("failed to create draft", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to create draft")
		return
	}

	c.JSON(http.StatusCreated, gin.H{"draft": created})
}

func (h *DraftsHandler) Update(c *gin.Context) {
	draftID, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid draft id")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	draft, err := h.drafts.GetByID(c, draftID)
	if err != nil {
		respondError(c, http.StatusNotFound, "draft not found")
		return
	}
	if draft.AuthorID != userID {
		respondError(c, http.StatusForbidden, "only the draft author can edit this draft")
		return
	}

	var req struct {
		Title    string `json:"title"`
		Content  string `json:"content"`
		Category string `json:"category"`
		Status   string `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if req.Title != "" && len(req.Title) > 200 {
		respondError(c, http.StatusBadRequest, "title exceeds 200 characters")
		return
	}

	updated, err := h.drafts.Update(c, draftID, req.Title, req.Content, req.Category, req.Status)
	if err != nil {
		reqLog(c, h.logger).Error("failed to update draft", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to update draft")
		return
	}

	c.JSON(http.StatusOK, gin.H{"draft": updated})
}

func (h *DraftsHandler) Delete(c *gin.Context) {
	draftID, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid draft id")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	draft, err := h.drafts.GetByID(c, draftID)
	if err != nil {
		respondError(c, http.StatusNotFound, "draft not found")
		return
	}

	if draft.AuthorID != userID && !isAdminUser(c, h.users, userID) {
		respondError(c, http.StatusForbidden, "only the draft author or an admin can delete this draft")
		return
	}

	if err := h.drafts.Archive(c, draftID); err != nil {
		reqLog(c, h.logger).Error("failed to archive draft", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to delete draft")
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "draft deleted"})
}

func (h *DraftsHandler) Endorse(c *gin.Context) {
	draftID, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid draft id")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	if _, err := h.drafts.GetByID(c, draftID); err != nil {
		respondError(c, http.StatusNotFound, "draft not found")
		return
	}

	endorsed, err := h.drafts.ToggleEndorsement(c, draftID, userID)
	if err != nil {
		reqLog(c, h.logger).Error("failed to toggle endorsement", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to toggle endorsement")
		return
	}

	c.JSON(http.StatusOK, gin.H{"endorsed": endorsed})
}

func (h *DraftsHandler) ListComments(c *gin.Context) {
	draftID, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid draft id")
		return
	}

	comments, err := h.drafts.ListComments(c, draftID)
	if err != nil {
		reqLog(c, h.logger).Error("failed to list comments", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to list comments")
		return
	}

	c.JSON(http.StatusOK, gin.H{"comments": comments})
}

func (h *DraftsHandler) AddComment(c *gin.Context) {
	draftID, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid draft id")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	if _, err := h.drafts.GetByID(c, draftID); err != nil {
		respondError(c, http.StatusNotFound, "draft not found")
		return
	}

	var req struct {
		Content string `json:"content"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}
	if req.Content == "" {
		respondError(c, http.StatusBadRequest, "content is required")
		return
	}

	authorName := ""
	if user, err := h.users.FindByID(c, userID); err == nil && user != nil {
		authorName = user.Username
	}

	comment := &models.DraftComment{
		DraftID:    draftID,
		AuthorID:   userID,
		AuthorName: authorName,
		Content:    req.Content,
	}

	created, err := h.drafts.AddComment(c, comment)
	if err != nil {
		reqLog(c, h.logger).Error("failed to add comment", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to add comment")
		return
	}

	c.JSON(http.StatusCreated, gin.H{"comment": created})
}
