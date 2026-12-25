package handlers

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
	"github.com/lobster-lobby/lobster-lobby/services"
)

// PolicyStore abstracts policy persistence for PolicyHandler testability.
type PolicyStore interface {
	Create(ctx context.Context, policy *models.Policy) error
	FindByID(ctx context.Context, id bson.ObjectID) (*models.Policy, error)
	FindBySlug(ctx context.Context, slug string) (*models.Policy, error)
	Update(ctx context.Context, id bson.ObjectID, updates bson.M) error
	Delete(ctx context.Context, id bson.ObjectID) error
	List(ctx context.Context, opts repository.PolicyListOpts) ([]models.Policy, int64, error)
	IncrementEngagement(ctx context.Context, id bson.ObjectID, field string) error
	AddLinkedPolicy(ctx context.Context, policyID, linkedID bson.ObjectID) error
	GenerateSlug(ctx context.Context, title string) (string, error)
}

type PolicyHandler struct {
	policies      PolicyStore
	users         UserFinder
	jwtSvc        *services.JWTService
	logger        *zap.Logger
	reputationSvc *services.ReputationService
	searchSvc     *services.SearchService
}

func NewPolicyHandler(policies PolicyStore, users UserFinder, jwtSvc *services.JWTService, logger *zap.Logger, reputationSvc *services.ReputationService, searchSvc *services.SearchService) *PolicyHandler {
	return &PolicyHandler{policies: policies, users: users, jwtSvc: jwtSvc, logger: logger, reputationSvc: reputationSvc, searchSvc: searchSvc}
}

func (h *PolicyHandler) CheckSimilar(c *gin.Context) {
	var req struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if req.Title == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "title is required"})
		return
	}

	similar, err := h.searchSvc.FindSimilar(c, req.Title, req.Summary)
	if err != nil {
		h.logger.Error("failed to find similar policies", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to check for similar policies"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"similar":    similar,
		"hasSimilar": len(similar) > 0,
	})
}

func (h *PolicyHandler) Create(c *gin.Context) {
	var req struct {
		Title               string   `json:"title"`
		Summary             string   `json:"summary"`
		Type                string   `json:"type"`
		Level               string   `json:"level"`
		State               string   `json:"state"`
		Status              string   `json:"status"`
		ExternalURL         string   `json:"externalUrl"`
		BillNumber          string   `json:"billNumber"`
		Tags                []string `json:"tags"`
		LinkedPolicies      []string `json:"linkedPolicies"`
		ParentPolicy        string   `json:"parentPolicy"`
		SkipSimilarityCheck bool     `json:"skipSimilarityCheck"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid user id"})
		return
	}

	// Similarity check: if not skipped, look for duplicates first
	var similarResults []services.SimilarPolicy
	if !req.SkipSimilarityCheck {
		similar, err := h.searchSvc.FindSimilar(c, req.Title, req.Summary)
		if err != nil {
			h.logger.Warn("similarity check failed, proceeding with creation", zap.Error(err))
		} else if len(similar) > 0 {
			c.JSON(http.StatusOK, gin.H{
				"similar": similar,
				"message": "Similar policies found. Set skipSimilarityCheck to proceed.",
			})
			return
		}
	} else {
		// When skipping, still fetch similar for auto-linking
		similar, err := h.searchSvc.FindSimilar(c, req.Title, req.Summary)
		if err != nil {
			h.logger.Warn("similarity check for auto-linking failed", zap.Error(err))
		} else {
			similarResults = similar
		}
	}

	slug, err := h.policies.GenerateSlug(c, req.Title)
	if err != nil {
		h.logger.Error("failed to generate slug", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate slug"})
		return
	}

	policy := &models.Policy{
		Title:       req.Title,
		Slug:        slug,
		Summary:     req.Summary,
		Type:        models.PolicyType(req.Type),
		Level:       models.PolicyLevel(req.Level),
		State:       req.State,
		Status:      models.PolicyStatus(req.Status),
		ExternalURL: req.ExternalURL,
		BillNumber:  req.BillNumber,
		Tags:        req.Tags,
		CreatedBy:   userID,
	}

	if len(req.LinkedPolicies) > 0 {
		linkedIDs := make([]bson.ObjectID, 0, len(req.LinkedPolicies))
		for _, idStr := range req.LinkedPolicies {
			if oid, err := bson.ObjectIDFromHex(idStr); err == nil {
				linkedIDs = append(linkedIDs, oid)
			}
		}
		policy.LinkedPolicies = linkedIDs
	}

	if req.ParentPolicy != "" {
		if oid, err := bson.ObjectIDFromHex(req.ParentPolicy); err == nil {
			policy.ParentPolicy = &oid
		}
	}

	if err := policy.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.policies.Create(c, policy); err != nil {
		h.logger.Error("failed to create policy", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create policy"})
		return
	}

	// Auto-link to top similar policy if similarity > 0.6
	if len(similarResults) > 0 && similarResults[0].Similarity > 0.6 {
		if linkedID, err := bson.ObjectIDFromHex(similarResults[0].ID); err == nil {
			go func() {
				ctx := c.Request.Context()
				if err := h.policies.AddLinkedPolicy(ctx, policy.ID, linkedID); err != nil {
					h.logger.Warn("failed to auto-link new policy", zap.Error(err))
				}
				if err := h.policies.AddLinkedPolicy(ctx, linkedID, policy.ID); err != nil {
					h.logger.Warn("failed to auto-link existing policy", zap.Error(err))
				}
			}()
		}
	}

	go func() {
		if err := h.reputationSvc.AwardPoints(c.Request.Context(), userID, models.ActionPolicyCreated, policy.ID.Hex(), "policy"); err != nil {
			h.logger.Error("failed to award reputation points", zap.Error(err))
		}
	}()

	go func() {
		if err := h.searchSvc.IndexPolicy(c.Request.Context(), policy); err != nil {
			h.logger.Warn("failed to index policy in search", zap.String("id", policy.ID.Hex()), zap.Error(err))
		}
	}()

	c.JSON(http.StatusCreated, gin.H{"policy": policy})
}

func (h *PolicyHandler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	perPage, _ := strconv.Atoi(c.DefaultQuery("perPage", "20"))

	var tags []string
	if tagsParam := c.Query("tags"); tagsParam != "" {
		tags = strings.Split(tagsParam, ",")
	}

	opts := repository.PolicyListOpts{
		Page:      page,
		PerPage:   perPage,
		Sort:      c.DefaultQuery("sort", "hot"),
		Type:      c.Query("type"),
		Level:     c.Query("level"),
		State:     c.Query("state"),
		Tags:      tags,
		CreatedBy: c.Query("createdBy"),
	}

	policies, total, err := h.policies.List(c, opts)
	if err != nil {
		h.logger.Error("failed to list policies", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list policies"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"policies": policies,
		"total":    total,
		"page":     page,
		"perPage":  perPage,
	})
}

func (h *PolicyHandler) Get(c *gin.Context) {
	idOrSlug := c.Param("id")

	var policy *models.Policy
	var err error

	if oid, parseErr := bson.ObjectIDFromHex(idOrSlug); parseErr == nil {
		policy, err = h.policies.FindByID(c, oid)
	} else {
		policy, err = h.policies.FindBySlug(c, idOrSlug)
	}

	if err != nil {
		h.logger.Error("failed to get policy", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get policy"})
		return
	}

	if policy == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "policy not found"})
		return
	}

	go func() {
		_ = h.policies.IncrementEngagement(c.Request.Context(), policy.ID, "engagement.viewCount")
	}()

	c.JSON(http.StatusOK, gin.H{"policy": policy})
}

func (h *PolicyHandler) Update(c *gin.Context) {
	idStr := c.Param("id")
	policyID, err := bson.ObjectIDFromHex(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid policy id"})
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid user id"})
		return
	}

	policy, err := h.policies.FindByID(c, policyID)
	if err != nil {
		h.logger.Error("failed to find policy", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to find policy"})
		return
	}
	if policy == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "policy not found"})
		return
	}

	if policy.CreatedBy != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "you can only edit your own policies"})
		return
	}

	var req struct {
		Title       *string  `json:"title"`
		Summary     *string  `json:"summary"`
		Tags        []string `json:"tags"`
		Status      *string  `json:"status"`
		ExternalURL *string  `json:"externalUrl"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	updates := bson.M{}

	if req.Title != nil {
		if len(*req.Title) < 5 || len(*req.Title) > 300 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "title must be between 5 and 300 characters"})
			return
		}
		updates["title"] = *req.Title
		newSlug, err := h.policies.GenerateSlug(c, *req.Title)
		if err != nil {
			h.logger.Error("failed to generate slug", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate slug"})
			return
		}
		updates["slug"] = newSlug
	}

	if req.Summary != nil {
		if len(*req.Summary) < 20 || len(*req.Summary) > 5000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "summary must be between 20 and 5000 characters"})
			return
		}
		updates["summary"] = *req.Summary
	}

	if req.Tags != nil {
		if len(req.Tags) > 10 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "tags cannot exceed 10 items"})
			return
		}
		updates["tags"] = req.Tags
	}

	if req.Status != nil {
		status := models.PolicyStatus(*req.Status)
		if status != models.PolicyStatusActive && status != models.PolicyStatusPassed &&
			status != models.PolicyStatusFailed && status != models.PolicyStatusWithdrawn {
			c.JSON(http.StatusBadRequest, gin.H{"error": "status must be one of: active, passed, failed, withdrawn"})
			return
		}
		updates["status"] = status
	}

	if req.ExternalURL != nil {
		updates["externalUrl"] = *req.ExternalURL
	}

	if len(updates) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "no updates provided"})
		return
	}

	if err := h.policies.Update(c, policyID, updates); err != nil {
		h.logger.Error("failed to update policy", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update policy"})
		return
	}

	updatedPolicy, _ := h.policies.FindByID(c, policyID)
	if updatedPolicy != nil {
		go func() {
			if err := h.searchSvc.IndexPolicy(c.Request.Context(), updatedPolicy); err != nil {
				h.logger.Warn("failed to re-index policy in search", zap.String("id", policyID.Hex()), zap.Error(err))
			}
		}()
	}
	c.JSON(http.StatusOK, gin.H{"policy": updatedPolicy})
}

func (h *PolicyHandler) Delete(c *gin.Context) {
	idStr := c.Param("id")
	policyID, err := bson.ObjectIDFromHex(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid policy id"})
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid user id"})
		return
	}

	policy, err := h.policies.FindByID(c, policyID)
	if err != nil {
		h.logger.Error("failed to find policy", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to find policy"})
		return
	}
	if policy == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "policy not found"})
		return
	}

	isOwner := policy.CreatedBy == userID

	isModerator := false
	user, err := h.users.FindByID(c, userID)
	if err == nil && user != nil {
		isModerator = user.Role == "moderator" || user.Role == "admin"
	}

	if !isOwner && !isModerator {
		c.JSON(http.StatusForbidden, gin.H{"error": "you can only delete your own policies"})
		return
	}

	if err := h.policies.Delete(c, policyID); err != nil {
		h.logger.Error("failed to delete policy", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete policy"})
		return
	}

	if h.searchSvc != nil {
		go func() {
			if err := h.searchSvc.RemovePolicy(context.Background(), policyID.Hex()); err != nil {
				h.logger.Warn("failed to remove policy from search", zap.String("id", policyID.Hex()), zap.Error(err))
			}
		}()
	}

	c.JSON(http.StatusOK, gin.H{"message": "policy archived"})
}

func (h *PolicyHandler) CreateAmendment(c *gin.Context) {
	parentIDStr := c.Param("id")
	parentID, err := bson.ObjectIDFromHex(parentIDStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid policy id"})
		return
	}

	parentPolicy, err := h.policies.FindByID(c, parentID)
	if err != nil {
		h.logger.Error("failed to find parent policy", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to find parent policy"})
		return
	}
	if parentPolicy == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "parent policy not found"})
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid user id"})
		return
	}

	var req struct {
		Title       string   `json:"title"`
		Summary     string   `json:"summary"`
		Level       string   `json:"level"`
		State       string   `json:"state"`
		ExternalURL string   `json:"externalUrl"`
		Tags        []string `json:"tags"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Inherit tags from parent if not provided
	tags := req.Tags
	if len(tags) == 0 {
		tags = parentPolicy.Tags
	}

	slug, err := h.policies.GenerateSlug(c, req.Title)
	if err != nil {
		h.logger.Error("failed to generate slug", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate slug"})
		return
	}

	amendment := &models.Policy{
		Title:          req.Title,
		Slug:           slug,
		Summary:        req.Summary,
		Type:           models.PolicyTypeProposed,
		Level:          models.PolicyLevel(req.Level),
		State:          req.State,
		Status:         models.PolicyStatusActive,
		ExternalURL:    req.ExternalURL,
		Tags:           tags,
		CreatedBy:      userID,
		ParentPolicy:   &parentID,
		LinkedPolicies: []bson.ObjectID{parentID},
	}

	if amendment.Level == "" {
		amendment.Level = parentPolicy.Level
	}
	if amendment.State == "" {
		amendment.State = parentPolicy.State
	}

	if err := amendment.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.policies.Create(c, amendment); err != nil {
		h.logger.Error("failed to create amendment", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create amendment"})
		return
	}

	// Bidirectional link: add amendment to parent's linkedPolicies
	go func() {
		ctx := c.Request.Context()
		if err := h.policies.AddLinkedPolicy(ctx, parentID, amendment.ID); err != nil {
			h.logger.Warn("failed to link amendment to parent", zap.Error(err))
		}
	}()

	go func() {
		if err := h.reputationSvc.AwardPoints(c.Request.Context(), userID, models.ActionPolicyCreated, amendment.ID.Hex(), "policy"); err != nil {
			h.logger.Error("failed to award reputation points", zap.Error(err))
		}
	}()

	go func() {
		if err := h.searchSvc.IndexPolicy(c.Request.Context(), amendment); err != nil {
			h.logger.Warn("failed to index amendment in search", zap.String("id", amendment.ID.Hex()), zap.Error(err))
		}
	}()

	c.JSON(http.StatusCreated, gin.H{"policy": amendment})
}
