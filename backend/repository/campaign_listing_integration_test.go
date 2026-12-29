package repository

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/lobster-lobby/lobster-lobby/models"
)

func TestArchivedCampaignListing(t *testing.T) {
	repo := NewCampaignRepository(getTestDB(t))
	ctx := t.Context()
	policy := bson.NewObjectID()
	archived := bson.NewObjectID()
	for _, status := range []models.CampaignStatus{models.CampaignStatusActive, models.CampaignStatusPaused, models.CampaignStatusCompleted, models.CampaignStatusArchived} {
		id := bson.NewObjectID()
		if status == models.CampaignStatusArchived {
			id = archived
		}
		if _, err := repo.coll.InsertOne(ctx, bson.M{"_id": id, "policyId": policy, "status": status, "title": "Garden", "slug": string(status)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, opts := range []CampaignListOpts{{}, {Search: "Garden", PolicyID: policy.Hex()}} {
		rows, total, err := repo.List(ctx, opts)
		if err != nil || total != 3 || len(rows) != 3 {
			t.Fatalf("default list: %d rows, total %d, error %v", len(rows), total, err)
		}
		for _, row := range rows {
			if row.Status == models.CampaignStatusArchived {
				t.Fatal("archived campaign in default results")
			}
		}
	}
	rows, err := repo.FindByPolicy(ctx, policy.Hex())
	if err != nil || len(rows) != 3 {
		t.Fatalf("policy list: %d rows, error %v", len(rows), err)
	}
	rows, total, err := repo.List(ctx, CampaignListOpts{Status: "archived"})
	if err != nil || total != 1 || len(rows) != 1 || rows[0].ID != archived {
		t.Fatalf("archive filter: %d rows, total %d, error %v", len(rows), total, err)
	}
	direct, err := repo.GetByID(ctx, archived.Hex())
	if err != nil || direct == nil || direct.ID != archived {
		t.Fatalf("direct link failed: %v", err)
	}
}
