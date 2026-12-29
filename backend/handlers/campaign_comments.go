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
	"github.com/lobster-lobby/lobster-lobby/repository"
)

type CampaignCommentHandler struct {
	comments   *repository.CampaignCommentRepository
	campaigns  *repository.CampaignRepository
	users      *repository.UserRepository
	events     *repository.CampaignEventRepository
	activities *repository.CampaignActivityRepository
	logger     *zap.Logger
}

func NewCampaignCommentHandler(
	comments *repository.CampaignCommentRepository,
	campaigns *repository.CampaignRepository,
	users *repository.UserRepository,
	events *repository.CampaignEventRepository,
	activities *repository.CampaignActivityRepository,
	logger *zap.Logger,
) *CampaignCommentHandler {
	return &CampaignCommentHandler{
		comments:   comments,
		campaigns:  campaigns,
		users:      users,
		events:     events,
		activities: activities,
		logger:     logger,
	}
}

// List handles GET /api/campaigns/:slug/comments
func (h *CampaignCommentHandler) List(c *gin.Context) {
	idOrSlug := c.Param("id")

	campaign, err := ResolveCampaign(c, h.campaigns, idOrSlug)
	if err != nil {
		reqLog(c, h.logger).Error("failed to get campaign", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to get campaign")
		return
	}
	if campaign == nil {
		respondError(c, http.StatusNotFound, "campaign not found")
		return
	}

	opts := repository.CampaignCommentListOpts{
		CampaignID: campaign.ID.Hex(),
		Sort:       c.DefaultQuery("sort", "newest"),
	}

	comments, err := h.comments.ListByCampaign(c, opts)
	if err != nil {
		reqLog(c, h.logger).Error("failed to list comments", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to list comments")
		return
	}

	// If authenticated, get user votes
	userVotes := map[string]int{}
	if userIDStr, exists := c.Get(middleware.ContextUserID); exists {
		commentIDs := make([]string, len(comments))
		for i, comment := range comments {
			commentIDs[i] = comment.ID.Hex()
		}
		if len(commentIDs) > 0 {
			votes, err := h.comments.GetBatchUserVotes(c, commentIDs, userIDStr.(string))
			if err == nil {
				userVotes = votes
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"comments":  comments,
		"userVotes": userVotes,
	})
}

// Create handles POST /api/campaigns/:slug/comments
func (h *CampaignCommentHandler) Create(c *gin.Context) {
	idOrSlug := c.Param("id")

	campaign, err := ResolveCampaign(c, h.campaigns, idOrSlug)
	if err != nil {
		reqLog(c, h.logger).Error("failed to get campaign", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to get campaign")
		return
	}
	if campaign == nil {
		respondError(c, http.StatusNotFound, "campaign not found")
		return
	}

	if !campaignAcceptsContributions(c, campaign) {
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	user, err := h.users.FindByID(c, userID)
	if err != nil || user == nil {
		respondError(c, http.StatusUnauthorized, "user not found")
		return
	}

	var req struct {
		Body     string  `json:"body"`
		ParentID *string `json:"parentId"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	comment := &models.CampaignComment{
		CampaignID: campaign.ID,
		AuthorID:   userID,
		AuthorName: user.Username,
		Body:       req.Body,
	}

	// Handle parent ID for replies
	if req.ParentID != nil && *req.ParentID != "" {
		parentOID, err := bson.ObjectIDFromHex(*req.ParentID)
		if err != nil {
			respondError(c, http.StatusBadRequest, "invalid parent id")
			return
		}
		// Verify parent exists and belongs to same campaign
		parent, err := h.comments.GetByID(c, *req.ParentID)
		if err != nil || parent == nil {
			respondError(c, http.StatusNotFound, "parent comment not found")
			return
		}
		if parent.CampaignID != campaign.ID {
			respondError(c, http.StatusBadRequest, "parent comment belongs to different campaign")
			return
		}
		// Enforce single level of nesting - cannot reply to a reply
		if parent.ParentID != nil {
			respondError(c, http.StatusBadRequest, "cannot reply to a reply")
			return
		}
		comment.ParentID = &parentOID
	}

	if err := comment.Validate(); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if !campaignWritable(c, h.campaigns, campaign.ID, newContribution) {
		return
	}
	if err := h.comments.Create(c, comment); err != nil {
		reqLog(c, h.logger).Error("failed to create comment", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to create comment")
		return
	}

	// Update campaign comment count asynchronously
	log := reqLog(c, h.logger)
	campaignID := campaign.ID.Hex()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		count, err := h.comments.CountByCampaign(ctx, campaignID)
		if err == nil {
			if _, err := h.campaigns.Update(ctx, campaignID, bson.M{
				"metrics.commentCount": int(count),
			}); err != nil {
				log.Warn("failed to update campaign comment count", zap.Error(err))
			}
		}
	}()

	// Record comment activity
	if h.activities != nil {
		go func() {
			activity := &models.CampaignActivity{
				Type:        models.CampaignActivityComment,
				UserID:      userID,
				CampaignID:  campaign.ID,
				Description: user.Username + " commented on the campaign",
			}
			if err := h.activities.Create(context.Background(), activity); err != nil {
				log.Warn("failed to record comment activity", zap.Error(err))
			}
		}()
	}

	c.JSON(http.StatusCreated, gin.H{"comment": comment})
}

// Update handles PUT /api/campaigns/:slug/comments/:id
func (h *CampaignCommentHandler) Update(c *gin.Context) {
	idOrSlug := c.Param("id")
	commentID := c.Param("commentId")

	// Resolve campaign to verify comment belongs to it
	campaign, err := ResolveCampaign(c, h.campaigns, idOrSlug)
	if err != nil || campaign == nil {
		respondError(c, http.StatusNotFound, "campaign not found")
		return
	}

	comment, err := h.comments.GetByID(c, commentID)
	if err != nil {
		reqLog(c, h.logger).Error("failed to get comment", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to get comment")
		return
	}
	if comment == nil {
		respondError(c, http.StatusNotFound, "comment not found")
		return
	}

	// Verify comment belongs to this campaign
	if comment.CampaignID != campaign.ID {
		respondError(c, http.StatusNotFound, "comment not found")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	// Only owner can edit
	if comment.AuthorID != userID {
		respondError(c, http.StatusForbidden, "you can only edit your own comments")
		return
	}

	var req struct {
		Body *string `json:"body"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if req.Body == nil {
		respondError(c, http.StatusBadRequest, "no updates provided")
		return
	}

	if len(*req.Body) < 1 || len(*req.Body) > 2000 {
		respondError(c, http.StatusBadRequest, "body must be between 1 and 2000 characters")
		return
	}

	updates := bson.M{"body": *req.Body}

	if !campaignWritable(c, h.campaigns, campaign.ID, editOrVote) {
		return
	}
	updatedComment, err := h.comments.Update(c, commentID, updates)
	if err != nil {
		reqLog(c, h.logger).Error("failed to update comment", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to update comment")
		return
	}

	c.JSON(http.StatusOK, gin.H{"comment": updatedComment})
}

// Delete handles DELETE /api/campaigns/:slug/comments/:id
func (h *CampaignCommentHandler) Delete(c *gin.Context) {
	idOrSlug := c.Param("id")
	commentID := c.Param("commentId")

	campaign, err := ResolveCampaign(c, h.campaigns, idOrSlug)
	if err != nil || campaign == nil {
		respondError(c, http.StatusNotFound, "campaign not found")
		return
	}

	comment, err := h.comments.GetByID(c, commentID)
	if err != nil {
		reqLog(c, h.logger).Error("failed to get comment", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to get comment")
		return
	}
	if comment == nil {
		respondError(c, http.StatusNotFound, "comment not found")
		return
	}

	// Verify comment belongs to this campaign
	if comment.CampaignID != campaign.ID {
		respondError(c, http.StatusNotFound, "comment not found")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	// Check authorization: owner or moderator
	if comment.AuthorID != userID && !isModeratorOrAdmin(c, h.users, userID) {
		respondError(c, http.StatusForbidden, "you can only delete your own comments")
		return
	}

	if err := h.comments.Delete(c, commentID); err != nil {
		reqLog(c, h.logger).Error("failed to delete comment", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to delete comment")
		return
	}

	// Update campaign comment count asynchronously
	// Use background context since request context may be cancelled after response
	log := reqLog(c, h.logger)
	campaignID := campaign.ID.Hex()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		count, err := h.comments.CountByCampaign(ctx, campaignID)
		if err == nil {
			if _, err := h.campaigns.Update(ctx, campaignID, bson.M{
				"metrics.commentCount": int(count),
			}); err != nil {
				log.Warn("failed to update campaign comment count", zap.Error(err))
			}
		}
	}()

	c.JSON(http.StatusOK, gin.H{"message": "comment deleted"})
}

// TogglePin handles PUT /api/campaigns/:id/comments/:commentId/pin
func (h *CampaignCommentHandler) TogglePin(c *gin.Context) {
	idOrSlug := c.Param("id")
	commentID := c.Param("commentId")

	campaign, err := ResolveCampaign(c, h.campaigns, idOrSlug)
	if err != nil || campaign == nil {
		respondError(c, http.StatusNotFound, "campaign not found")
		return
	}

	comment, err := h.comments.GetByID(c, commentID)
	if err != nil {
		reqLog(c, h.logger).Error("failed to get comment", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to get comment")
		return
	}
	if comment == nil {
		respondError(c, http.StatusNotFound, "comment not found")
		return
	}

	if comment.CampaignID != campaign.ID {
		respondError(c, http.StatusNotFound, "comment not found")
		return
	}

	// Only campaign creator or admin can pin
	userIDStr, exists := c.Get(middleware.ContextUserID)
	if !exists {
		respondError(c, http.StatusUnauthorized, "authentication required")
		return
	}
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	if campaign.CreatedBy != userID && !isAdminUser(c, h.users, userID) {
		respondError(c, http.StatusForbidden, "only the campaign creator or an admin can pin comments")
		return
	}

	// If pinning (not already pinned), enforce max 3
	if !comment.Pinned {
		pinnedCount, err := h.comments.CountPinnedByCampaign(c, campaign.ID.Hex())
		if err != nil {
			reqLog(c, h.logger).Error("failed to count pinned comments", zap.Error(err))
			respondError(c, http.StatusInternalServerError, "failed to toggle pin")
			return
		}
		if pinnedCount >= 3 {
			respondError(c, http.StatusBadRequest, "maximum of 3 pinned comments per campaign")
			return
		}
	}

	updatedComment, err := h.comments.Update(c, commentID, bson.M{"pinned": !comment.Pinned})
	if err != nil {
		reqLog(c, h.logger).Error("failed to toggle pin", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to toggle pin")
		return
	}

	c.JSON(http.StatusOK, gin.H{"comment": updatedComment})
}

// Vote handles POST /api/campaigns/:slug/comments/:id/vote
func (h *CampaignCommentHandler) Vote(c *gin.Context) {
	idOrSlug := c.Param("id")
	commentID := c.Param("commentId")

	// Resolve campaign to verify comment belongs to it
	campaign, err := ResolveCampaign(c, h.campaigns, idOrSlug)
	if err != nil || campaign == nil {
		respondError(c, http.StatusNotFound, "campaign not found")
		return
	}

	comment, err := h.comments.GetByID(c, commentID)
	if err != nil {
		reqLog(c, h.logger).Error("failed to get comment", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to get comment")
		return
	}
	if comment == nil {
		respondError(c, http.StatusNotFound, "comment not found")
		return
	}

	// Verify comment belongs to this campaign
	if comment.CampaignID != campaign.ID {
		respondError(c, http.StatusNotFound, "comment not found")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)

	var req struct {
		Value int `json:"value"` // 1, -1
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if req.Value != 1 && req.Value != -1 {
		respondError(c, http.StatusBadRequest, "value must be 1 or -1")
		return
	}

	if !campaignWritable(c, h.campaigns, campaign.ID, editOrVote) {
		return
	}
	newVote, err := h.comments.ToggleVote(c, commentID, userIDStr.(string), req.Value)
	if err != nil {
		reqLog(c, h.logger).Error("failed to toggle vote", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to vote")
		return
	}

	// Get updated comment
	updatedComment, err := h.comments.GetByID(c, commentID)
	if err != nil {
		reqLog(c, h.logger).Warn("failed to reload comment after vote", zap.Error(err))
		updatedComment = comment
	}

	c.JSON(http.StatusOK, gin.H{
		"comment":  updatedComment,
		"userVote": newVote,
	})
}
