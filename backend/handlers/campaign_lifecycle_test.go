package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/repository"
)

func TestCampaignContributionStatus(t *testing.T) {
	uri := os.Getenv("MONGODB_TEST_URI")
	if uri == "" {
		uri = os.Getenv("MONGODB_URI")
	}
	if uri == "" {
		t.Skip("requires MongoDB")
	}
	db, err := repository.Connect(uri, "ll_test_"+bson.NewObjectID().Hex())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		defer db.Disconnect()
		if err := db.Database.Drop(ctx); err != nil {
			t.Error(err)
		}
	})
	campaigns := repository.NewCampaignRepository(db)
	users := repository.NewUserRepository(db)
	uid := bson.NewObjectID()
	if _, err := db.Database.Collection("users").InsertOne(t.Context(), bson.M{"_id": uid}); err != nil {
		t.Fatal(err)
	}
	assets := NewAssetHandler(nil, campaigns, users, nil, nil, zap.NewNop())
	comments := NewCampaignCommentHandler(nil, campaigns, users, nil, nil, zap.NewNop())
	for _, status := range []string{"paused", "completed", "active"} {
		id := bson.NewObjectID()
		if _, err := db.Database.Collection("campaigns").InsertOne(t.Context(), bson.M{"_id": id, "status": status}); err != nil {
			t.Fatal(err)
		}
		for name, handle := range map[string]gin.HandlerFunc{"text": assets.CreateTextAsset, "upload": assets.UploadAsset, "comment": comments.Create} {
			t.Run(status+"/"+name, func(t *testing.T) {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Params = gin.Params{{Key: "id", Value: id.Hex()}}
				c.Set(middleware.ContextUserID, uid.Hex())
				c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
				handle(c)
				if status == "active" {
					// Active campaigns reach normal input validation for the empty request.
					if w.Code != http.StatusBadRequest {
						t.Errorf("expected input validation, got %d", w.Code)
					}
				} else if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), status) {
					t.Errorf("expected %s conflict, got %d", status, w.Code)
				}
			})
		}
	}
}
