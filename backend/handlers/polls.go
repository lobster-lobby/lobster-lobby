package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
)

// PollStore abstracts poll persistence for PollsHandler testability.
type PollStore interface {
	Create(ctx context.Context, poll *models.Poll) (*models.Poll, error)
	ListByPolicy(ctx context.Context, policyID bson.ObjectID) ([]models.Poll, error)
	GetByID(ctx context.Context, id bson.ObjectID) (*models.Poll, error)
	Delete(ctx context.Context, id bson.ObjectID) error
	Vote(ctx context.Context, pollID, userID bson.ObjectID, optionIDs []bson.ObjectID) (*models.Poll, error)
}

type PollsHandler struct {
	polls  PollStore
	users  UserFinder
	logger *zap.Logger
}

func NewPollsHandler(polls PollStore, users UserFinder, logger *zap.Logger) *PollsHandler {
	return &PollsHandler{polls: polls, users: users, logger: logger}
}

func (h *PollsHandler) ListByPolicy(c *gin.Context) {
	policyID, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid policy id")
		return
	}

	polls, err := h.polls.ListByPolicy(c, policyID)
	if err != nil {
		reqLog(c, h.logger).Error("failed to list polls", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to list polls")
		return
	}

	c.JSON(http.StatusOK, gin.H{"polls": polls})
}

func (h *PollsHandler) Create(c *gin.Context) {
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
		Question    string     `json:"question"`
		Options     []string   `json:"options"`
		MultiSelect bool       `json:"multiSelect"`
		EndsAt      *time.Time `json:"endsAt"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if req.Question == "" {
		respondError(c, http.StatusBadRequest, "question is required")
		return
	}
	if len(req.Question) > 280 {
		respondError(c, http.StatusBadRequest, "question exceeds 280 characters")
		return
	}
	if len(req.Options) < 2 || len(req.Options) > 6 {
		respondError(c, http.StatusBadRequest, "polls require 2-6 options")
		return
	}

	options := make([]models.PollOption, len(req.Options))
	for i, text := range req.Options {
		if text == "" {
			respondError(c, http.StatusBadRequest, "option text cannot be empty")
			return
		}
		if len(text) > 200 {
			respondError(c, http.StatusBadRequest, "option text exceeds 200 characters")
			return
		}
		options[i] = models.PollOption{Text: text}
	}

	authorName := ""
	if user, err := h.users.FindByID(c, userID); err == nil && user != nil {
		authorName = user.Username
	}

	poll := &models.Poll{
		PolicyID:    policyID,
		AuthorID:    userID,
		AuthorName:  authorName,
		Question:    req.Question,
		Options:     options,
		MultiSelect: req.MultiSelect,
		EndsAt:      req.EndsAt,
	}

	created, err := h.polls.Create(c, poll)
	if err != nil {
		reqLog(c, h.logger).Error("failed to create poll", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to create poll")
		return
	}

	c.JSON(http.StatusCreated, gin.H{"poll": created})
}

func (h *PollsHandler) Vote(c *gin.Context) {
	pollID, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid poll id")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	var req struct {
		OptionIDs []string `json:"optionIds"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.OptionIDs) == 0 {
		respondError(c, http.StatusBadRequest, "at least one option is required")
		return
	}

	poll, err := h.polls.GetByID(c, pollID)
	if err != nil {
		respondError(c, http.StatusNotFound, "poll not found")
		return
	}
	if poll.Status == "closed" {
		respondError(c, http.StatusBadRequest, "poll is closed")
		return
	}
	if poll.EndsAt != nil && time.Now().After(*poll.EndsAt) {
		respondError(c, http.StatusBadRequest, "poll has ended")
		return
	}
	if !poll.MultiSelect && len(req.OptionIDs) > 1 {
		respondError(c, http.StatusBadRequest, "this poll only allows a single selection")
		return
	}

	optionIDs := make([]bson.ObjectID, 0, len(req.OptionIDs))
	for _, idStr := range req.OptionIDs {
		oid, err := bson.ObjectIDFromHex(idStr)
		if err != nil {
			respondError(c, http.StatusBadRequest, "invalid option id: "+idStr)
			return
		}
		found := false
		for _, opt := range poll.Options {
			if opt.ID == oid {
				found = true
				break
			}
		}
		if !found {
			respondError(c, http.StatusBadRequest, "option not found in poll")
			return
		}
		optionIDs = append(optionIDs, oid)
	}

	updated, err := h.polls.Vote(c, pollID, userID, optionIDs)
	if err != nil {
		reqLog(c, h.logger).Error("failed to vote on poll", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to record vote")
		return
	}

	c.JSON(http.StatusOK, gin.H{"poll": updated})
}

func (h *PollsHandler) Delete(c *gin.Context) {
	pollID, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid poll id")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	poll, err := h.polls.GetByID(c, pollID)
	if err != nil {
		respondError(c, http.StatusNotFound, "poll not found")
		return
	}

	if poll.AuthorID != userID && !isAdminUser(c, h.users, userID) {
		respondError(c, http.StatusForbidden, "only the poll author or an admin can delete this poll")
		return
	}

	if err := h.polls.Delete(c, pollID); err != nil {
		reqLog(c, h.logger).Error("failed to delete poll", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to delete poll")
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "poll deleted"})
}
