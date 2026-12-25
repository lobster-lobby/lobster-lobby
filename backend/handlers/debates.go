package handlers

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
	"github.com/lobster-lobby/lobster-lobby/services"
)

type DebatesHandler struct {
	debates       *repository.DebateRepository
	users         *repository.UserRepository
	logger        *zap.Logger
	reputationSvc *services.ReputationService
}

func NewDebatesHandler(debates *repository.DebateRepository, users *repository.UserRepository, logger *zap.Logger, reputationSvc *services.ReputationService) *DebatesHandler {
	return &DebatesHandler{debates: debates, users: users, logger: logger, reputationSvc: reputationSvc}
}

var slugRegexp = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = slugRegexp.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

func (h *DebatesHandler) CreateDebate(c *gin.Context) {
	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	var req struct {
		Title       string `json:"title"`
		Description string `json:"description"`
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
		respondError(c, http.StatusBadRequest, "title exceeds maximum length of 200 characters")
		return
	}
	if len(req.Description) > 5000 {
		respondError(c, http.StatusBadRequest, "description exceeds maximum length of 5000 characters")
		return
	}

	slug := slugify(req.Title)
	if slug == "" {
		respondError(c, http.StatusBadRequest, "title must contain alphanumeric characters")
		return
	}

	debate := &models.Debate{
		Slug:        slug,
		Title:       req.Title,
		Description: req.Description,
		CreatorID:   userID,
	}

	created, err := h.debates.CreateDebate(c, debate)
	if err != nil {
		reqLog(c, h.logger).Error("failed to create debate", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to create debate")
		return
	}

	c.JSON(http.StatusCreated, gin.H{"debate": created})
}

func (h *DebatesHandler) ListDebates(c *gin.Context) {
	page := parseQueryInt(c, "page", 1)
	perPage := parseQueryInt(c, "perPage", 20)

	debates, total, err := h.debates.ListDebates(c, page, perPage)
	if err != nil {
		reqLog(c, h.logger).Error("failed to list debates", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to list debates")
		return
	}

	if debates == nil {
		debates = []models.DebateResponse{}
	}

	c.JSON(http.StatusOK, gin.H{
		"debates": debates,
		"total":   total,
		"page":    page,
	})
}

func (h *DebatesHandler) GetDebate(c *gin.Context) {
	slug := c.Param("slug")
	if slug == "" {
		respondError(c, http.StatusBadRequest, "slug is required")
		return
	}

	debate, err := h.debates.GetDebateBySlug(c, slug)
	if err != nil {
		respondError(c, http.StatusNotFound, "debate not found")
		return
	}

	sort := c.DefaultQuery("sort", "top")
	if sort != "newest" && sort != "top" && sort != "controversial" {
		sort = "top"
	}

	limit := parseQueryInt(c, "limit", 50)
	offset := parseQueryInt(c, "offset", 0)

	var arguments []models.ArgumentResponse
	if sort == "controversial" {
		arguments, err = h.debates.ListArgumentsControversial(c, debate.ID)
	} else {
		arguments, err = h.debates.ListArguments(c, debate.ID, sort, limit, offset)
	}
	if err != nil {
		reqLog(c, h.logger).Error("failed to list arguments", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to list arguments")
		return
	}

	// Enrich with user votes if authenticated
	if userIDStr, exists := c.Get(middleware.ContextUserID); exists {
		if userID, err := bson.ObjectIDFromHex(userIDStr.(string)); err == nil {
			for i := range arguments {
				arguments[i].UserVote = h.debates.GetUserVote(c, userID, arguments[i].ID)
			}
		}
	}

	if arguments == nil {
		arguments = []models.ArgumentResponse{}
	}

	c.JSON(http.StatusOK, gin.H{
		"debate":    debate,
		"arguments": arguments,
	})
}

func (h *DebatesHandler) CreateArgument(c *gin.Context) {
	slug := c.Param("slug")
	debate, err := h.debates.GetDebateBySlug(c, slug)
	if err != nil {
		respondError(c, http.StatusNotFound, "debate not found")
		return
	}

	if debate.Status != "open" {
		respondError(c, http.StatusBadRequest, "debate is closed")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	// Check if user is banned
	user, err := h.users.FindByID(c, userID)
	if err == nil && user != nil && user.Banned {
		respondError(c, http.StatusForbidden, "Banned users cannot post")
		return
	}

	userType := "human"
	if ut, exists := c.Get(middleware.ContextUserType); exists {
		userType = ut.(string)
	}

	var req struct {
		Content string `json:"content"`
		Side    string `json:"side"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if req.Side != "pro" && req.Side != "con" {
		respondError(c, http.StatusBadRequest, "side must be one of: pro, con")
		return
	}

	if req.Content == "" {
		respondError(c, http.StatusBadRequest, "content is required")
		return
	}

	if len(req.Content) > 10000 {
		respondError(c, http.StatusBadRequest, "content exceeds maximum length of 10000 characters")
		return
	}

	arg := &models.Argument{
		DebateID:   debate.ID,
		AuthorID:   userID,
		AuthorType: userType,
		Side:       req.Side,
		Content:    req.Content,
	}

	created, err := h.debates.CreateArgument(c, arg)
	if err != nil {
		reqLog(c, h.logger).Error("failed to create argument", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to create argument")
		return
	}

	// Award reputation points
	log := reqLog(c, h.logger)
	go func() {
		if err := h.reputationSvc.AwardPoints(context.Background(), userID, models.ActionCommentPosted, created.ID.Hex(), "argument"); err != nil {
			log.Warn("failed to award reputation points", zap.Error(err))
		}
	}()

	c.JSON(http.StatusCreated, gin.H{"argument": created})
}

func (h *DebatesHandler) VoteOnArgument(c *gin.Context) {
	slug := c.Param("slug")
	debate, err := h.debates.GetDebateBySlug(c, slug)
	if err != nil {
		respondError(c, http.StatusNotFound, "debate not found")
		return
	}

	argIDStr := c.Param("id")
	argID, err := bson.ObjectIDFromHex(argIDStr)
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid argument id")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	// Look up argument to validate it belongs to this debate and prevent self-voting.
	argument, err := h.debates.GetArgumentByID(c, argID)
	if err != nil {
		respondError(c, http.StatusNotFound, "argument not found")
		return
	}
	if argument.DebateID != debate.ID {
		respondError(c, http.StatusBadRequest, "argument does not belong to this debate")
		return
	}
	if userID == argument.AuthorID {
		respondError(c, http.StatusBadRequest, "cannot vote on your own argument")
		return
	}

	var req struct {
		Value int `json:"value"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if req.Value != 1 && req.Value != -1 {
		respondError(c, http.StatusBadRequest, "value must be 1 or -1")
		return
	}

	newValue, err := h.debates.ToggleVote(c, userID, argID, debate.ID, req.Value)
	if err != nil {
		reqLog(c, h.logger).Error("failed to vote on argument", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to record vote")
		return
	}

	// Award reputation to the argument author.
	// Use newValue (the resolved toggle result) — skip if vote was removed (0).
	if newValue != 0 {
		log := reqLog(c, h.logger)
		authorID := argument.AuthorID
		go func() {
			action := models.ActionUpvoteReceived
			if newValue == -1 {
				action = models.ActionDownvoteReceived
			}
			if err := h.reputationSvc.AwardPoints(context.Background(), authorID, action, argID.Hex(), "argument"); err != nil {
				log.Warn("failed to award vote reputation", zap.Error(err))
			}
		}()
	}

	c.JSON(http.StatusOK, gin.H{"vote": newValue})
}

func (h *DebatesHandler) FlagArgument(c *gin.Context) {
	slug := c.Param("slug")
	debate, err := h.debates.GetDebateBySlug(c, slug)
	if err != nil {
		respondError(c, http.StatusNotFound, "debate not found")
		return
	}

	argIDStr := c.Param("id")
	argID, err := bson.ObjectIDFromHex(argIDStr)
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid argument id")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	argument, err := h.debates.GetArgumentByID(c, argID)
	if err != nil {
		respondError(c, http.StatusNotFound, "argument not found")
		return
	}
	if argument.DebateID != debate.ID {
		respondError(c, http.StatusBadRequest, "argument does not belong to this debate")
		return
	}

	var req struct {
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	validReasons := map[string]bool{"spam": true, "harassment": true, "misinformation": true, "off-topic": true}
	if !validReasons[req.Reason] {
		respondError(c, http.StatusBadRequest, "reason must be one of: spam, harassment, misinformation, off-topic")
		return
	}

	flag := &models.Flag{
		ArgumentID: argID,
		DebateID:   debate.ID,
		UserID:     userID,
		Reason:     req.Reason,
	}

	if err := h.debates.CreateFlag(c, flag); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			respondError(c, http.StatusConflict, "you have already flagged this argument")
			return
		}
		reqLog(c, h.logger).Error("failed to create flag", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to create flag")
		return
	}

	// Check flag count and auto-flag at threshold
	count, err := h.debates.GetFlagCount(c, argID)
	if err != nil {
		reqLog(c, h.logger).Warn("failed to count flags for argument", zap.String("argumentId", argID.Hex()), zap.Error(err))
	} else if count >= 3 {
		if flagErr := h.debates.UpdateArgumentFlagged(c, argID, true, int(count)); flagErr != nil {
			reqLog(c, h.logger).Warn("failed to auto-flag argument at threshold", zap.String("argumentId", argID.Hex()), zap.Error(flagErr))
		}
	}

	c.JSON(http.StatusCreated, gin.H{"flag": flag})
}
