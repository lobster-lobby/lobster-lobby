package handlers

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
)

// ResolveCampaign looks up a campaign by ID or slug.
// If idOrSlug is a valid ObjectID, it looks up by ID; otherwise by slug.
func ResolveCampaign(ctx context.Context, campaigns *repository.CampaignRepository, idOrSlug string) (*models.Campaign, error) {
	if oid, parseErr := bson.ObjectIDFromHex(idOrSlug); parseErr == nil {
		return campaigns.GetByID(ctx, oid.Hex())
	}
	return campaigns.FindBySlug(ctx, idOrSlug)
}

func campaignAcceptsContributions(c *gin.Context, campaign *models.Campaign) bool {
	switch campaign.Status {
	case models.CampaignStatusPaused, models.CampaignStatusCompleted, models.CampaignStatusArchived:
		respondError(c, http.StatusConflict, "This campaign is "+string(campaign.Status)+" and does not accept new assets or comments.")
		return false
	}
	return true
}

type campaignWrite int

const (
	newContribution campaignWrite = iota
	editOrVote
)

// Recheck after reading the request body, which may take a long time for uploads.
func campaignWritable(c *gin.Context, campaigns AssetCampaignStore, id bson.ObjectID, action campaignWrite) bool {
	campaign, err := campaigns.GetByID(c, id.Hex())
	if err != nil {
		respondError(c, http.StatusInternalServerError, "failed to check campaign status")
		return false
	}
	if campaign == nil {
		respondError(c, http.StatusNotFound, "campaign not found")
		return false
	}
	if action == newContribution {
		return campaignAcceptsContributions(c, campaign)
	}
	if campaign.Status == models.CampaignStatusCompleted || campaign.Status == models.CampaignStatusArchived {
		respondError(c, http.StatusConflict, "This campaign is "+string(campaign.Status)+" and does not accept edits or votes.")
		return false
	}
	return true
}
