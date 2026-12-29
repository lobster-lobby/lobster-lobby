package handlers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
)

func agentSubmission(c *gin.Context, user *models.User) bool {
	return user.Type == "agent" || agentRequest(c)
}

func agentRequest(c *gin.Context) bool {
	return c.GetString(middleware.ContextUserType) == "agent" ||
		c.GetString(middleware.ContextAuthMethod) == "apikey"
}

// createAssetAddedEvent creates a campaign event for an added asset.
func (h *AssetHandler) createAssetAddedEvent(c *gin.Context, campaignID bson.ObjectID, asset *models.CampaignAsset) {
	if h.events == nil {
		return
	}
	event := &models.CampaignEvent{
		CampaignID:  campaignID,
		Type:        models.CampaignEventAssetAdded,
		Title:       "Asset Added",
		Description: asset.Title + " was submitted by " + asset.CreatedByUsername,
		Metadata: map[string]any{
			"assetId":    asset.ID.Hex(),
			"assetTitle": asset.Title,
			"assetType":  string(asset.Type),
			"authorName": asset.CreatedByUsername,
		},
	}
	log := reqLog(c, h.logger)
	// Fire and forget
	go func() {
		ctx := context.Background()
		if err := h.events.Create(ctx, event); err != nil {
			log.Warn("failed to create asset_added event", zap.Error(err))
		}
	}()
}

const (
	maxImageSize = 10 * 1024 * 1024 // 10MB
	maxPDFSize   = 25 * 1024 * 1024 // 25MB
	assetDataDir = "data/campaign-assets"
)

var allowedMimeTypes = map[string]bool{
	"image/png":       true,
	"image/jpeg":      true,
	"image/svg+xml":   true,
	"application/pdf": true,
}

// AssetStore abstracts asset repository operations for testability.
type AssetStore interface {
	Create(ctx context.Context, asset *models.CampaignAsset) error
	GetByID(ctx context.Context, id string) (*models.CampaignAsset, error)
	List(ctx context.Context, opts repository.AssetListOpts) ([]models.CampaignAsset, int64, error)
	Update(ctx context.Context, id string, updates bson.M) (*models.CampaignAsset, error)
	Delete(ctx context.Context, id string) error
	IncrementDownload(ctx context.Context, id string) error
	IncrementShare(ctx context.Context, id string, platform string) error
	GetVote(ctx context.Context, assetID, userID string) (*models.AssetVote, error)
	SetVote(ctx context.Context, assetID, userID string, value int) error
	CountByCampaign(ctx context.Context, campaignID string) (int64, error)
	GetBatchVotes(ctx context.Context, assetIDs []string, userID string) (map[string]int, error)
}

// AssetCampaignStore abstracts campaign repository operations used by AssetHandler.
type AssetCampaignStore interface {
	GetByID(ctx context.Context, id string) (*models.Campaign, error)
	Update(ctx context.Context, id string, updates bson.M) (*models.Campaign, error)
	IncrMetric(ctx context.Context, id string, field string, delta int) error
	RecalcTrending(ctx context.Context, id string) error
}

type AssetHandler struct {
	assets     AssetStore
	campaigns  AssetCampaignStore
	users      UserFinder
	events     *repository.CampaignEventRepository
	activities *repository.CampaignActivityRepository
	logger     *zap.Logger
	dataDir    string
}

func NewAssetHandler(
	assets AssetStore,
	campaigns AssetCampaignStore,
	users UserFinder,
	events *repository.CampaignEventRepository,
	activities *repository.CampaignActivityRepository,
	logger *zap.Logger,
) *AssetHandler {
	return &AssetHandler{
		assets:     assets,
		campaigns:  campaigns,
		users:      users,
		events:     events,
		activities: activities,
		logger:     logger,
		dataDir:    assetDataDir,
	}
}

func (h *AssetHandler) baseDir() string {
	if h.dataDir != "" {
		return h.dataDir
	}
	return assetDataDir
}

func resolveAssetDir(baseDir string, campaignID, assetID bson.ObjectID) (string, error) {
	if campaignID.IsZero() || assetID.IsZero() {
		return "", fmt.Errorf("invalid asset identifiers")
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	dirPath := filepath.Join(absBase, campaignID.Hex(), assetID.Hex())
	rel, err := filepath.Rel(absBase, dirPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("asset directory escapes base directory")
	}
	return dirPath, nil
}

func resolveAssetFilePath(baseDir string, asset *models.CampaignAsset) (string, string, error) {
	if asset == nil {
		return "", "", fmt.Errorf("asset is nil")
	}
	dirPath, err := resolveAssetDir(baseDir, asset.CampaignID, asset.ID)
	if err != nil {
		return "", "", err
	}
	normalized := strings.ReplaceAll(asset.FileName, "\\", "/")
	safeName := filepath.Base(normalized)
	if safeName == "" || safeName == "." || safeName == ".." {
		return "", "", fmt.Errorf("invalid asset filename")
	}
	filePath := filepath.Join(dirPath, safeName)
	rel, err := filepath.Rel(dirPath, filePath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", "", fmt.Errorf("asset file path escapes asset directory")
	}
	return filePath, safeName, nil
}

func safeHeaderFilename(name string) string {
	name = strings.ReplaceAll(name, "\"", "")
	name = strings.ReplaceAll(name, "\r", "")
	name = strings.ReplaceAll(name, "\n", "")
	return name
}

// CreateTextAsset handles POST /api/campaigns/:id/assets
func (h *AssetHandler) CreateTextAsset(c *gin.Context) {
	campaignID := c.Param("id")

	campaign, err := h.campaigns.GetByID(c, campaignID)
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
		Title               string `json:"title"`
		Type                string `json:"type"`
		Content             string `json:"content"`
		Description         string `json:"description"`
		SubjectLine         string `json:"subjectLine"`
		SuggestedRecipients string `json:"suggestedRecipients"`
		AIGenerated         bool   `json:"aiGenerated"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	asset := &models.CampaignAsset{
		CampaignID:          campaign.ID,
		CreatedBy:           userID,
		CreatedByUsername:   user.Username,
		Title:               req.Title,
		Type:                models.AssetType(req.Type),
		Content:             req.Content,
		Description:         req.Description,
		SubjectLine:         req.SubjectLine,
		SuggestedRecipients: req.SuggestedRecipients,
		AIGenerated:         req.AIGenerated || agentSubmission(c, user),
	}

	if err := asset.Validate(); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if !asset.IsTextBased() {
		respondError(c, http.StatusBadRequest, "this endpoint is for text-based assets only, use /upload for file assets")
		return
	}

	if !campaignWritable(c, h.campaigns, campaign.ID, newContribution) {
		return
	}
	if err := h.assets.Create(c, asset); err != nil {
		reqLog(c, h.logger).Error("failed to create asset", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to create asset")
		return
	}

	// Update campaign asset count
	h.updateCampaignAssetCount(c, campaignID)

	// Create asset_added event
	h.createAssetAddedEvent(c, campaign.ID, asset)

	// Record upload activity
	h.recordActivity(c, campaign.ID, userID, models.CampaignActivityUpload, user.Username+" uploaded asset: "+asset.Title)

	c.JSON(http.StatusCreated, gin.H{"asset": asset})
}

// UploadAsset handles POST /api/campaigns/:id/assets/upload
func (h *AssetHandler) UploadAsset(c *gin.Context) {
	campaignID := c.Param("id")

	campaign, err := h.campaigns.GetByID(c, campaignID)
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

	// Parse multipart form
	if err := c.Request.ParseMultipartForm(maxPDFSize); err != nil {
		respondError(c, http.StatusBadRequest, "file too large")
		return
	}

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		respondError(c, http.StatusBadRequest, "file is required")
		return
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			reqLog(c, h.logger).Warn("failed to close uploaded file", zap.Error(closeErr))
		}
	}()

	// Detect MIME type from file bytes (first 512), ignoring client-supplied Content-Type.
	sniff := make([]byte, 512)
	n, readErr := file.Read(sniff)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		reqLog(c, h.logger).Error("failed to read uploaded file", zap.Error(readErr))
		respondError(c, http.StatusInternalServerError, "failed to read file")
		return
	}
	mimeType := http.DetectContentType(sniff[:n])
	// Trim any parameters (e.g. "; charset=utf-8")
	if idx := strings.Index(mimeType, ";"); idx != -1 {
		mimeType = strings.TrimSpace(mimeType[:idx])
	}
	// http.DetectContentType can't distinguish SVG — check original header as fallback
	// only when the sniffed type is generic text/xml or text/plain.
	if mimeType == "text/xml; charset=utf-8" || mimeType == "text/plain; charset=utf-8" || mimeType == "text/xml" || mimeType == "text/plain" {
		ct := header.Header.Get("Content-Type")
		if ct == "image/svg+xml" {
			mimeType = "image/svg+xml"
		}
	}
	// Seek back to beginning so the full file can be read during save.
	if seeker, ok := file.(io.Seeker); ok {
		if _, err := seeker.Seek(0, io.SeekStart); err != nil {
			reqLog(c, h.logger).Error("failed to rewind uploaded file", zap.Error(err))
			respondError(c, http.StatusInternalServerError, "failed to save file")
			return
		}
	}
	if !allowedMimeTypes[mimeType] {
		respondError(c, http.StatusBadRequest, "file type not allowed, must be PNG, JPEG, SVG, or PDF")
		return
	}

	// Validate size
	maxSize := int64(maxImageSize)
	if mimeType == "application/pdf" {
		maxSize = maxPDFSize
	}
	if header.Size > maxSize {
		respondError(c, http.StatusBadRequest, fmt.Sprintf("file too large, max %dMB", maxSize/(1024*1024)))
		return
	}

	// Get form values
	title := c.PostForm("title")
	assetType := c.PostForm("type")
	description := c.PostForm("description")
	aiGenerated := c.PostForm("aiGenerated") == "true" || agentSubmission(c, user)

	// Create asset first to get ID
	asset := &models.CampaignAsset{
		ID:                bson.NewObjectID(),
		CampaignID:        campaign.ID,
		CreatedBy:         userID,
		CreatedByUsername: user.Username,
		Title:             title,
		Type:              models.AssetType(assetType),
		Description:       description,
		FileName:          header.Filename,
		FileSize:          header.Size,
		MimeType:          mimeType,
		AIGenerated:       aiGenerated,
	}

	// Basic validation
	if len(asset.Title) < 3 || len(asset.Title) > 200 {
		respondError(c, http.StatusBadRequest, "title must be between 3 and 200 characters")
		return
	}

	if !models.ValidAssetTypes[asset.Type] {
		respondError(c, http.StatusBadRequest, "invalid asset type")
		return
	}

	// Create directory structure from DB campaign ID and asset ID
	if !campaignWritable(c, h.campaigns, campaign.ID, newContribution) {
		return
	}
	dirPath, err := resolveAssetDir(h.baseDir(), campaign.ID, asset.ID)
	if err != nil {
		reqLog(c, h.logger).Error("failed to resolve asset directory", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to save file")
		return
	}
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		reqLog(c, h.logger).Error("failed to create asset directory", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to save file")
		return
	}

	// Sanitize filename
	safeFilename := sanitizeFilename(header.Filename)
	filePath := filepath.Join(dirPath, safeFilename)

	// Save file
	dst, err := os.Create(filePath)
	if err != nil {
		reqLog(c, h.logger).Error("failed to create file", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to save file")
		return
	}
	saved := false
	defer func() {
		if !saved {
			if rmErr := os.RemoveAll(dirPath); rmErr != nil {
				reqLog(c, h.logger).Warn("failed to clean up asset directory", zap.Error(rmErr))
			}
		}
	}()
	dstClosed := false
	defer func() {
		if !dstClosed {
			if closeErr := dst.Close(); closeErr != nil {
				reqLog(c, h.logger).Warn("failed to close saved file", zap.Error(closeErr))
			}
		}
	}()

	if _, err := io.Copy(dst, file); err != nil {
		reqLog(c, h.logger).Error("failed to write file", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to save file")
		return
	}
	dstClosed = true
	if err := dst.Close(); err != nil {
		reqLog(c, h.logger).Error("failed to close saved file", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to save file")
		return
	}

	// Set file URL
	asset.FileURL = fmt.Sprintf("/api/campaigns/%s/assets/%s/file", campaign.ID.Hex(), asset.ID.Hex())
	asset.FileName = safeFilename

	if !campaignWritable(c, h.campaigns, campaign.ID, newContribution) {
		return
	}
	if err := h.assets.Create(c, asset); err != nil {
		reqLog(c, h.logger).Error("failed to create asset", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to create asset")
		return
	}

	saved = true

	// Update campaign asset count
	h.updateCampaignAssetCount(c, campaign.ID.Hex())

	// Create asset_added event
	h.createAssetAddedEvent(c, campaign.ID, asset)

	// Record upload activity
	h.recordActivity(c, campaign.ID, userID, models.CampaignActivityUpload, user.Username+" uploaded file: "+asset.Title)

	c.JSON(http.StatusCreated, gin.H{"asset": asset})
}

// List handles GET /api/campaigns/:id/assets
func (h *AssetHandler) List(c *gin.Context) {
	campaignID := c.Param("id")

	campaign, err := h.campaigns.GetByID(c, campaignID)
	if err != nil {
		reqLog(c, h.logger).Error("failed to get campaign", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to get campaign")
		return
	}
	if campaign == nil {
		respondError(c, http.StatusNotFound, "campaign not found")
		return
	}

	page := parseQueryInt(c, "page", 1)
	perPage := parseQueryInt(c, "perPage", 20)

	opts := repository.AssetListOpts{
		CampaignID: campaignID,
		Page:       page,
		PerPage:    perPage,
		Sort:       c.DefaultQuery("sort", "top"),
		Type:       c.Query("type"),
	}

	assets, total, err := h.assets.List(c, opts)
	if err != nil {
		reqLog(c, h.logger).Error("failed to list assets", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to list assets")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"assets":  assets,
		"total":   total,
		"page":    page,
		"perPage": perPage,
	})
}

// Get handles GET /api/campaigns/:id/assets/:assetId
func (h *AssetHandler) Get(c *gin.Context) {
	campaignID := c.Param("id")
	assetID := c.Param("assetId")

	asset, err := h.assets.GetByID(c, assetID)
	if err != nil {
		reqLog(c, h.logger).Error("failed to get asset", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to get asset")
		return
	}
	if asset == nil || asset.CampaignID.Hex() != campaignID {
		respondError(c, http.StatusNotFound, "asset not found")
		return
	}

	// Get user vote if authenticated
	userVote := 0
	if userIDStr, exists := c.Get(middleware.ContextUserID); exists {
		vote, voteErr := h.assets.GetVote(c, asset.ID.Hex(), userIDStr.(string))
		if voteErr != nil {
			reqLog(c, h.logger).Warn("failed to load user vote for asset", zap.Error(voteErr))
		} else if vote != nil {
			userVote = vote.Value
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"asset":    asset,
		"userVote": userVote,
	})
}

// ServeFile handles GET /api/campaigns/:id/assets/:assetId/file
func (h *AssetHandler) ServeFile(c *gin.Context) {
	campaignID := c.Param("id")
	assetID := c.Param("assetId")

	asset, err := h.assets.GetByID(c, assetID)
	if err != nil || asset == nil || asset.CampaignID.Hex() != campaignID {
		respondError(c, http.StatusNotFound, "asset not found")
		return
	}

	if asset.FileName == "" {
		respondError(c, http.StatusNotFound, "no file associated with this asset")
		return
	}

	filePath, safeName, err := resolveAssetFilePath(h.baseDir(), asset)
	if err != nil {
		respondError(c, http.StatusNotFound, "file not found")
		return
	}

	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		respondError(c, http.StatusNotFound, "file not found")
		return
	}

	c.Header("Content-Disposition", fmt.Sprintf("inline; filename=\"%s\"", safeHeaderFilename(safeName)))
	c.File(filePath)
}

// Download handles POST /api/campaigns/:id/assets/:assetId/download
func (h *AssetHandler) Download(c *gin.Context) {
	campaignID := c.Param("id")
	assetID := c.Param("assetId")

	asset, err := h.assets.GetByID(c, assetID)
	if err != nil || asset == nil || asset.CampaignID.Hex() != campaignID {
		respondError(c, http.StatusNotFound, "asset not found")
		return
	}

	// Increment download count
	if err := h.assets.IncrementDownload(c, asset.ID.Hex()); err != nil {
		reqLog(c, h.logger).Warn("failed to increment download count", zap.Error(err))
	}

	// Update campaign metrics
	h.incrementCampaignDownloads(c, asset.CampaignID.Hex())

	if asset.FileName != "" {
		// File asset - serve file
		filePath, safeName, err := resolveAssetFilePath(h.baseDir(), asset)
		if err != nil {
			respondError(c, http.StatusNotFound, "file not found")
			return
		}
		if _, err := os.Stat(filePath); os.IsNotExist(err) {
			respondError(c, http.StatusNotFound, "file not found")
			return
		}
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", safeHeaderFilename(safeName)))
		c.File(filePath)
	} else {
		// Text asset - return JSON
		c.JSON(http.StatusOK, gin.H{
			"asset":   asset,
			"message": "download tracked",
		})
	}
}

// BatchVotes handles GET /api/campaigns/:slug/assets/votes?ids=id1,id2,...
func (h *AssetHandler) BatchVotes(c *gin.Context) {
	idsParam := c.Query("ids")
	if idsParam == "" {
		c.JSON(http.StatusOK, gin.H{"votes": map[string]int{}})
		return
	}

	ids := strings.Split(idsParam, ",")
	// Trim whitespace
	for i, id := range ids {
		ids[i] = strings.TrimSpace(id)
	}

	userIDStr, exists := c.Get(middleware.ContextUserID)
	if !exists {
		c.JSON(http.StatusOK, gin.H{"votes": map[string]int{}})
		return
	}

	votes, err := h.assets.GetBatchVotes(c, ids, userIDStr.(string))
	if err != nil {
		reqLog(c, h.logger).Error("failed to get batch votes", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to get votes")
		return
	}

	c.JSON(http.StatusOK, gin.H{"votes": votes})
}

// Vote handles POST /api/campaigns/:id/assets/:assetId/vote
func (h *AssetHandler) Vote(c *gin.Context) {
	campaignID := c.Param("id")
	assetID := c.Param("assetId")

	asset, err := h.assets.GetByID(c, assetID)
	if err != nil || asset == nil || asset.CampaignID.Hex() != campaignID {
		respondError(c, http.StatusNotFound, "asset not found")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)

	var req struct {
		Value int `json:"value"` // 1, -1, or 0 to clear
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if req.Value != 1 && req.Value != -1 && req.Value != 0 {
		respondError(c, http.StatusBadRequest, "value must be 1, -1, or 0")
		return
	}

	if !campaignWritable(c, h.campaigns, asset.CampaignID, editOrVote) {
		return
	}
	if err := h.assets.SetVote(c, assetID, userIDStr.(string), req.Value); err != nil {
		reqLog(c, h.logger).Error("failed to set vote", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to vote")
		return
	}

	// Get updated asset
	updatedAsset, err := h.assets.GetByID(c, assetID)
	if err != nil {
		reqLog(c, h.logger).Warn("failed to reload asset after vote", zap.Error(err))
		updatedAsset = asset
	}

	c.JSON(http.StatusOK, gin.H{
		"asset":    updatedAsset,
		"userVote": req.Value,
	})
}

// Share handles POST /api/campaigns/:id/assets/:assetId/share
func (h *AssetHandler) Share(c *gin.Context) {
	campaignID := c.Param("id")
	assetID := c.Param("assetId")

	asset, err := h.assets.GetByID(c, assetID)
	if err != nil || asset == nil || asset.CampaignID.Hex() != campaignID {
		respondError(c, http.StatusNotFound, "asset not found")
		return
	}

	var req struct {
		Platform string `json:"platform"` // twitter, facebook, email, print, other
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	validPlatforms := map[string]bool{
		"twitter":  true,
		"facebook": true,
		"email":    true,
		"print":    true,
		"other":    true,
	}

	if !validPlatforms[req.Platform] {
		respondError(c, http.StatusBadRequest, "platform must be twitter, facebook, email, print, or other")
		return
	}

	if err := h.assets.IncrementShare(c, assetID, req.Platform); err != nil {
		reqLog(c, h.logger).Error("failed to increment share", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to track share")
		return
	}

	// Update campaign metrics
	h.incrementCampaignShares(c, campaignID, req.Platform)

	// Record share activity
	if userIDStr, exists := c.Get(middleware.ContextUserID); exists {
		if userID, idErr := bson.ObjectIDFromHex(userIDStr.(string)); idErr == nil {
			h.recordActivity(c, asset.CampaignID, userID, models.CampaignActivityShare, "Shared asset on "+req.Platform)
		} else {
			reqLog(c, h.logger).Warn("invalid user id in context during share", zap.Error(idErr))
		}
	}

	// Get updated asset
	updatedAsset, err := h.assets.GetByID(c, assetID)
	if err != nil {
		reqLog(c, h.logger).Warn("failed to reload asset after share", zap.Error(err))
		updatedAsset = asset
	}

	c.JSON(http.StatusOK, gin.H{
		"asset":   updatedAsset,
		"message": "share tracked",
	})
}

// Update handles PATCH /api/campaigns/:id/assets/:assetId
func (h *AssetHandler) Update(c *gin.Context) {
	campaignID := c.Param("id")
	assetID := c.Param("assetId")

	asset, err := h.assets.GetByID(c, assetID)
	if err != nil || asset == nil || asset.CampaignID.Hex() != campaignID {
		respondError(c, http.StatusNotFound, "asset not found")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	// Check ownership
	if asset.CreatedBy != userID {
		respondError(c, http.StatusForbidden, "you can only edit your own assets")
		return
	}

	var req struct {
		Title               *string `json:"title"`
		Content             *string `json:"content"`
		Description         *string `json:"description"`
		SubjectLine         *string `json:"subjectLine"`
		SuggestedRecipients *string `json:"suggestedRecipients"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, err.Error())
		return
	}

	updates := bson.M{}

	if req.Title != nil {
		if len(*req.Title) < 3 || len(*req.Title) > 200 {
			respondError(c, http.StatusBadRequest, "title must be between 3 and 200 characters")
			return
		}
		updates["title"] = *req.Title
	}

	if req.Content != nil {
		if len(*req.Content) < 10 || len(*req.Content) > 50000 {
			respondError(c, http.StatusBadRequest, "content must be between 10 and 50000 characters")
			return
		}
		updates["content"] = *req.Content
	}

	if req.Description != nil {
		if len(*req.Description) > 1000 {
			respondError(c, http.StatusBadRequest, "description must be at most 1000 characters")
			return
		}
		updates["description"] = *req.Description
	}

	if req.SubjectLine != nil {
		updates["subjectLine"] = *req.SubjectLine
	}

	if req.SuggestedRecipients != nil {
		updates["suggestedRecipients"] = *req.SuggestedRecipients
	}

	if len(updates) == 0 {
		respondError(c, http.StatusBadRequest, "no updates provided")
		return
	}

	if !campaignWritable(c, h.campaigns, asset.CampaignID, editOrVote) {
		return
	}
	if agentRequest(c) {
		updates["aiGenerated"] = true
	}
	updatedAsset, err := h.assets.Update(c, assetID, updates)
	if err != nil {
		reqLog(c, h.logger).Error("failed to update asset", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to update asset")
		return
	}

	c.JSON(http.StatusOK, gin.H{"asset": updatedAsset})
}

// Delete handles DELETE /api/campaigns/:id/assets/:assetId
func (h *AssetHandler) Delete(c *gin.Context) {
	campaignID := c.Param("id")
	assetID := c.Param("assetId")

	asset, err := h.assets.GetByID(c, assetID)
	if err != nil || asset == nil || asset.CampaignID.Hex() != campaignID {
		respondError(c, http.StatusNotFound, "asset not found")
		return
	}

	userIDStr, _ := c.Get(middleware.ContextUserID)
	userID, err := bson.ObjectIDFromHex(userIDStr.(string))
	if err != nil {
		respondError(c, http.StatusUnauthorized, "invalid user id")
		return
	}

	// Check authorization: owner or moderator
	if asset.CreatedBy != userID && !isModeratorOrAdmin(c, h.users, userID) {
		respondError(c, http.StatusForbidden, "you can only delete your own assets")
		return
	}

	// Delete file if exists using DB-derived path
	if asset.FileName != "" {
		if dirPath, err := resolveAssetDir(h.baseDir(), asset.CampaignID, asset.ID); err == nil {
			if rmErr := os.RemoveAll(dirPath); rmErr != nil {
				reqLog(c, h.logger).Warn("failed to remove asset directory", zap.String("dir", dirPath), zap.Error(rmErr))
			}
		}
	}

	if err := h.assets.Delete(c, asset.ID.Hex()); err != nil {
		reqLog(c, h.logger).Error("failed to delete asset", zap.Error(err))
		respondError(c, http.StatusInternalServerError, "failed to delete asset")
		return
	}

	// Update campaign asset count
	h.updateCampaignAssetCount(c, asset.CampaignID.Hex())

	c.JSON(http.StatusOK, gin.H{"message": "asset deleted"})
}

// Helper functions

func (h *AssetHandler) updateCampaignAssetCount(c *gin.Context, campaignID string) {
	count, err := h.assets.CountByCampaign(c, campaignID)
	if err != nil {
		reqLog(c, h.logger).Warn("failed to count assets", zap.Error(err))
		return
	}
	// Asset count is always a recount (set, not delta), so $set it atomically.
	if _, err := h.campaigns.Update(c, campaignID, bson.M{
		"metrics.assetCount": int(count),
	}); err != nil {
		reqLog(c, h.logger).Warn("failed to update campaign asset count", zap.Error(err))
	}
}

func (h *AssetHandler) incrementCampaignDownloads(c *gin.Context, campaignID string) {
	if err := h.campaigns.IncrMetric(c, campaignID, "totalDownloads", 1); err != nil {
		reqLog(c, h.logger).Warn("failed to update campaign downloads", zap.Error(err))
	}
	if err := h.campaigns.RecalcTrending(c, campaignID); err != nil {
		reqLog(c, h.logger).Warn("failed to recalculate campaign trending score", zap.Error(err))
	}
}

func (h *AssetHandler) incrementCampaignShares(c *gin.Context, campaignID, platform string) {
	if err := h.campaigns.IncrMetric(c, campaignID, "totalShares", 1); err != nil {
		reqLog(c, h.logger).Warn("failed to update campaign shares", zap.Error(err))
	}
	if err := h.campaigns.IncrMetric(c, campaignID, "sharesByPlatform."+platform, 1); err != nil {
		reqLog(c, h.logger).Warn("failed to update campaign shares by platform", zap.Error(err))
	}
	if err := h.campaigns.RecalcTrending(c, campaignID); err != nil {
		reqLog(c, h.logger).Warn("failed to recalculate campaign trending score", zap.Error(err))
	}
}

func (h *AssetHandler) recordActivity(c *gin.Context, campaignID, userID bson.ObjectID, actType models.CampaignActivityType, desc string) {
	if h.activities == nil {
		return
	}
	log := reqLog(c, h.logger)
	go func() {
		activity := &models.CampaignActivity{
			Type:        actType,
			UserID:      userID,
			CampaignID:  campaignID,
			Description: desc,
		}
		if err := h.activities.Create(context.Background(), activity); err != nil {
			log.Warn("failed to record campaign activity", zap.Error(err))
		}
	}()
}

func sanitizeFilename(filename string) string {
	// Get base name and extension
	ext := filepath.Ext(filename)
	base := strings.TrimSuffix(filepath.Base(filename), ext)

	// Remove any path traversal attempts
	base = strings.ReplaceAll(base, "..", "")
	base = strings.ReplaceAll(base, "/", "")
	base = strings.ReplaceAll(base, "\\", "")

	// Replace spaces and special chars
	base = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, base)

	// Truncate if too long
	if len(base) > 100 {
		base = base[:100]
	}

	if base == "" {
		base = "file"
	}

	return base + ext
}
