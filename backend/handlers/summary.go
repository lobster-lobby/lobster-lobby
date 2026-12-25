package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
	"github.com/lobster-lobby/lobster-lobby/services"
)

type SummaryHandler struct {
	summary       *repository.SummaryPointRepository
	comments      *repository.CommentRepository
	policies      *repository.PolicyRepository
	users         *repository.UserRepository
	logger        *zap.Logger
	reputationSvc *services.ReputationService
}

func NewSummaryHandler(
	summary *repository.SummaryPointRepository,
	comments *repository.CommentRepository,
	policies *repository.PolicyRepository,
	users *repository.UserRepository,
	logger *zap.Logger,
	reputationSvc *services.ReputationService,
) *SummaryHandler {
	return &SummaryHandler{
		summary:       summary,
		comments:      comments,
		policies:      policies,
		users:         users,
		logger:        logger,
		reputationSvc: reputationSvc,
	}
}

func (h *SummaryHandler) ListSummary(c *gin.Context) {
	policyIDStr := c.Param("id")
	policyID, err := bson.ObjectIDFromHex(policyIDStr)
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid policy id")
		return
	}

	includeHidden := c.DefaultQuery("all", "") == "true"

	points, err := h.summary.ListByPolicy(c, policyID, includeHidden)
	if err != nil {
		reqLog(c, h.logger).Error("failed to list summary points", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to list summary points")
		return
	}

	// Get current user ID if authenticated
	var userID *bson.ObjectID
	if userIDStr, exists := c.Get(middleware.ContextUserID); exists {
		if uid, err := bson.ObjectIDFromHex(userIDStr.(string)); err == nil {
			userID = &uid
		}
	}

	// Group by position
	grouped := map[string][]models.SummaryPointResponse{
		"support":   {},
		"oppose":    {},
		"consensus": {},
	}

	for _, p := range points {
		resp := h.summary.EnrichResponse(c, p, userID)
		grouped[p.Position] = append(grouped[p.Position], resp)
	}

	c.JSON(http.StatusOK, gin.H{
		"support":   grouped["support"],
		"oppose":    grouped["oppose"],
		"consensus": grouped["consensus"],
	})
}

func (h *SummaryHandler) CreatePoint(c *gin.Context) {
	policyIDStr := c.Param("id")
	policyID, err := bson.ObjectIDFromHex(policyIDStr)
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
		Content         string `json:"content"`
		Position        string `json:"position"`
		SourceCommentID string `json:"sourceCommentId"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	point := &models.SummaryPoint{
		PolicyID: policyID,
		AuthorID: userID,
		Content:  req.Content,
		Position: req.Position,
	}

	if req.SourceCommentID != "" {
		srcID, err := bson.ObjectIDFromHex(req.SourceCommentID)
		if err != nil {
			respondError(c, http.StatusBadRequest, "invalid source comment id")
			return
		}
		// Verify the source comment exists and belongs to this policy
		comment, err := h.comments.FindByID(c, srcID)
		if err != nil || comment == nil {
			respondError(c, http.StatusBadRequest, "source comment not found")
			return
		}
		if comment.PolicyID != policyID {
			respondError(c, http.StatusBadRequest, "source comment belongs to a different policy")
			return
		}
		point.SourceCommentID = &srcID
	}

	if err := point.Validate(); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	created, err := h.summary.Create(c, point)
	if err != nil {
		reqLog(c, h.logger).Error("failed to create summary point", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to create summary point")
		return
	}

	c.JSON(http.StatusCreated, gin.H{"point": created})
}

func (h *SummaryHandler) EndorsePoint(c *gin.Context) {
	pointIDStr := c.Param("pointId")
	pointID, err := bson.ObjectIDFromHex(pointIDStr)
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid point id")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	var req struct {
		Position string `json:"position"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if req.Position != "support" && req.Position != "oppose" && req.Position != "consensus" {
		respondError(c, http.StatusBadRequest, "position must be one of: support, oppose, consensus")
		return
	}

	// Verify point exists
	point, err := h.summary.FindByID(c, pointID)
	if err != nil || point == nil {
		respondError(c, http.StatusNotFound, "summary point not found")
		return
	}

	// Cannot endorse own point
	if point.AuthorID == userID {
		respondError(c, http.StatusBadRequest, "cannot endorse your own summary point")
		return
	}

	// Fetch user for verified status and rep tier
	user, err := h.users.FindByID(c, userID)
	if err != nil || user == nil {
		reqLog(c, h.logger).Error("failed to fetch user for endorsement", zap.String("userId", userID.Hex()), zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to fetch user")
		return
	}

	endorsement := models.Endorsement{
		UserID:    userID,
		Position:  req.Position,
		Verified:  user.Verified,
		RepTier:   user.Reputation.Tier,
		CreatedAt: time.Now().UTC(),
	}

	if err := h.summary.AddEndorsement(c, pointID, endorsement); err != nil {
		reqLog(c, h.logger).Error("failed to endorse point", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to endorse point")
		return
	}

	// Award reputation to point author
	log := reqLog(c, h.logger)
	go func() {
		if err := h.reputationSvc.AwardPoints(context.Background(), point.AuthorID, models.ActionEndorsementReceived, pointID.Hex(), "summaryPoint"); err != nil {
			log.Warn("failed to award endorsement reputation", zap.Error(err))
		}
	}()

	c.JSON(http.StatusOK, gin.H{"message": "endorsement recorded"})
}

func (h *SummaryHandler) RemoveEndorsement(c *gin.Context) {
	pointIDStr := c.Param("pointId")
	pointID, err := bson.ObjectIDFromHex(pointIDStr)
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid point id")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	if err := h.summary.RemoveEndorsement(c, pointID, userID); err != nil {
		if err == mongo.ErrNoDocuments {
			respondError(c, http.StatusNotFound, "endorsement not found")
			return
		}
		reqLog(c, h.logger).Error("failed to remove endorsement", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to remove endorsement")
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "endorsement removed"})
}
