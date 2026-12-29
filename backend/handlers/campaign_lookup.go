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
	case models.CampaignStatusPaused, models.CampaignStatusCompleted:
		respondError(c, http.StatusConflict, "This campaign is "+string(campaign.Status)+" and does not accept new assets or comments.")
		return false
	}
	return true
}
