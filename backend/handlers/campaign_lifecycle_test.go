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

func campaignTestDB(t *testing.T) *repository.MongoDB {
	t.Helper()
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
	return db
}

func TestCampaignContributionStatus(t *testing.T) {
	db := campaignTestDB(t)
	campaigns := repository.NewCampaignRepository(db)
	users := repository.NewUserRepository(db)
	uid := bson.NewObjectID()
	if _, err := db.Database.Collection("users").InsertOne(t.Context(), bson.M{"_id": uid}); err != nil {
		t.Fatal(err)
	}
	assets := NewAssetHandler(nil, campaigns, users, nil, nil, zap.NewNop())
	comments := NewCampaignCommentHandler(nil, campaigns, users, nil, nil, zap.NewNop())
	for _, status := range []string{"paused", "completed", "archived", "active"} {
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

func TestCampaignOwnership(t *testing.T) {
	db := campaignTestDB(t)
	add := func(collection string, fields bson.M) bson.ObjectID {
		t.Helper()
		id := bson.NewObjectID()
		fields["_id"] = id
		if _, err := db.Database.Collection(collection).InsertOne(t.Context(), fields); err != nil {
			t.Fatal(err)
		}
		return id
	}
	creator := add("users", bson.M{"role": "user", "reputation": bson.M{"score": 50}})
	author := add("users", bson.M{"role": "user", "reputation": bson.M{"score": 49}})
	moderator := add("users", bson.M{"role": "moderator"})
	admin := add("users", bson.M{"role": "admin"})
	id := add("campaigns", bson.M{"createdBy": creator, "status": "active"})
	comment := add("campaign_comments", bson.M{"campaignId": id, "authorId": author})
	key := add("api_keys", bson.M{"userId": author, "revoked": false})
	users := repository.NewUserRepository(db)
	campaigns := repository.NewCampaignRepository(db)
	h := NewCampaignHandler(campaigns, repository.NewPolicyRepository(db), users, nil, nil, nil, zap.NewNop())
	comments := NewCampaignCommentHandler(repository.NewCampaignCommentRepository(db), campaigns, users, nil, nil, zap.NewNop())
	keys := NewAPIKeyHandler(repository.NewAPIKeyRepository(db), nil)
	check := func(handler gin.HandlerFunc, actor, target bson.ObjectID, method, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: target.Hex()}, {Key: "commentId", Value: comment.Hex()}}
		c.Set(middleware.ContextUserID, actor.Hex())
		c.Request = httptest.NewRequest(method, "/", strings.NewReader(body))
		handler(c)
		if w.Code != want {
			t.Fatalf("%s returned %d, want %d", method, w.Code, want)
		}
	}
	policy := add("policies", bson.M{"status": "ready_for_campaign"})
	body := `{"policyId":"` + policy.Hex() + `","title":"Community gardens","objective":"Grow more vegetables","target":"City council","description":"Create garden plots for local residents."}`
	check(h.Create, author, id, http.MethodPost, body, http.StatusForbidden)
	check(h.Create, creator, id, http.MethodPost, body, http.StatusCreated)
	check(h.UpdateStatus, author, id, http.MethodPatch, `{"status":"completed"}`, http.StatusForbidden)
	check(h.UpdateStatus, creator, id, http.MethodPatch, `{"status":"paused"}`, http.StatusOK)
	check(h.UpdateStatus, moderator, id, http.MethodPatch, `{"status":"active"}`, http.StatusOK)
	check(comments.TogglePin, moderator, id, http.MethodPut, "", http.StatusForbidden)
	check(comments.TogglePin, creator, id, http.MethodPut, "", http.StatusOK)
	check(comments.TogglePin, admin, id, http.MethodPut, "", http.StatusOK)
	check(comments.Delete, creator, id, http.MethodDelete, "", http.StatusForbidden)
	check(keys.Delete, creator, key, http.MethodDelete, "", http.StatusNotFound)
	if err := db.Database.Collection("api_keys").FindOne(t.Context(), bson.M{"_id": key, "revoked": false}).Err(); err != nil {
		t.Fatal(err)
	}
	check(keys.Delete, author, key, http.MethodDelete, "", http.StatusOK)
	if err := db.Database.Collection("api_keys").FindOne(t.Context(), bson.M{"_id": key, "revoked": true}).Err(); err != nil {
		t.Fatal(err)
	}
	check(comments.Delete, author, id, http.MethodDelete, "", http.StatusOK)
}

func TestCampaignCreationRequiresHuman(t *testing.T) {
	db := campaignTestDB(t)
	h := NewCampaignHandler(repository.NewCampaignRepository(db), repository.NewPolicyRepository(db), repository.NewUserRepository(db), nil, nil, nil, zap.NewNop())
	for _, tc := range []struct{ name, stored, claimed, method string }{
		{"agent", "agent", "agent", "jwt"},
		{"stored agent", "agent", "human", "jwt"},
		{"agent identity", "human", "agent", "jwt"},
		{"API key", "human", "human", "apikey"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := bson.NewObjectID()
			_, err := db.Database.Collection("users").InsertOne(t.Context(), bson.M{"_id": id, "type": tc.stored, "reputation": bson.M{"score": 500}})
			if err != nil {
				t.Fatal(err)
			}
			r := gin.New()
			r.POST("/api/campaigns", func(c *gin.Context) {
				c.Set(middleware.ContextUserID, id.Hex())
				c.Set(middleware.ContextUserType, tc.claimed)
				c.Set(middleware.ContextAuthMethod, tc.method)
				h.Create(c)
			})
			w := httptest.NewRecorder()
			body := `{"policyId":"` + bson.NewObjectID().Hex() + `","title":"Community gardens","objective":"Grow more vegetables","target":"City council","description":"Create garden plots for local residents."}`
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/campaigns", strings.NewReader(body)))
			if w.Code != http.StatusForbidden {
				t.Fatalf("got %d, want 403", w.Code)
			}
		})
	}
}
