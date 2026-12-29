package handlers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
)

type campaignFixture struct {
	db                             *repository.MongoDB
	assets                         *AssetHandler
	comments                       *CampaignCommentHandler
	campaign, user, asset, comment bson.ObjectID
}

func newCampaignFixture(t *testing.T, status string) *campaignFixture {
	t.Helper()
	db := campaignTestDB(t)
	insert := func(name string, fields bson.M) bson.ObjectID {
		id := bson.NewObjectID()
		fields["_id"] = id
		if _, err := db.Database.Collection(name).InsertOne(t.Context(), fields); err != nil {
			t.Fatal(err)
		}
		return id
	}
	campaigns := repository.NewCampaignRepository(db)
	users := repository.NewUserRepository(db)
	f := &campaignFixture{db: db,
		assets:   NewAssetHandler(repository.NewAssetRepository(db), campaigns, users, nil, nil, zap.NewNop()),
		comments: NewCampaignCommentHandler(repository.NewCampaignCommentRepository(db), campaigns, users, nil, nil, zap.NewNop()),
		campaign: insert("campaigns", bson.M{"status": status}), user: insert("users", bson.M{"type": "human", "username": "owner"})}
	f.assets.dataDir = t.TempDir()
	f.asset = insert("campaign_assets", bson.M{"campaignId": f.campaign, "createdBy": f.user, "content": "Initial text"})
	f.comment = insert("campaign_comments", bson.M{"campaignId": f.campaign, "authorId": f.user, "body": "Initial comment"})
	return f
}

func (f *campaignFixture) check(t *testing.T, handler gin.HandlerFunc, req *http.Request, method string, want int) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Set(middleware.ContextUserID, f.user.Hex())
	c.Set(middleware.ContextUserType, "human")
	c.Set(middleware.ContextAuthMethod, method)
	c.Params = gin.Params{{Key: "id", Value: f.campaign.Hex()}, {Key: "assetId", Value: f.asset.Hex()}, {Key: "commentId", Value: f.comment.Hex()}}
	handler(c)
	if w.Code != want {
		t.Errorf("got %d, want %d: %s", w.Code, want, w.Body.String())
	}
}

func TestCampaignReadOnly(t *testing.T) {
	for _, status := range []string{"completed", "archived"} {
		t.Run(status, func(t *testing.T) {
			f := newCampaignFixture(t, status)
			for _, tc := range []struct {
				name, method, body string
				handler            gin.HandlerFunc
				want               int
			}{
				{"edit asset", "PATCH", `{"content":"Replacement text"}`, f.assets.Update, 409},
				{"edit comment", "PATCH", `{"body":"Updated"}`, f.comments.Update, 409},
				{"vote asset", "POST", `{"value":1}`, f.assets.Vote, 409},
				{"vote comment", "POST", `{"value":1}`, f.comments.Vote, 409},
				{"delete asset", "DELETE", "", f.assets.Delete, 200},
				{"delete comment", "DELETE", "", f.comments.Delete, 200},
			} {
				t.Run(tc.name, func(t *testing.T) {
					f.check(t, tc.handler, httptest.NewRequest(tc.method, "/", strings.NewReader(tc.body)), "jwt", tc.want)
				})
			}
		})
	}
}

func TestAssetEditLabel(t *testing.T) {
	f := newCampaignFixture(t, "active")
	for i, method := range []string{"jwt", "apikey", "jwt"} {
		req := httptest.NewRequest("PATCH", "/", strings.NewReader(`{"content":"New text via `+method+`","aiGenerated":false}`))
		f.check(t, f.assets.Update, req, method, 200)
		a, err := f.assets.assets.GetByID(t.Context(), f.asset.Hex())
		if err != nil || a == nil {
			t.Fatal("missing asset", err)
		}
		if a.AIGenerated != (i > 0) {
			t.Errorf("edit %d via %s: unexpected label %t", i, method, a.AIGenerated)
		}
	}
}

type pauseBody struct {
	io.ReadCloser
	pause func()
}

func (b *pauseBody) Read(p []byte) (int, error) {
	if b.pause != nil {
		b.pause()
		b.pause = nil
	}
	return b.ReadCloser.Read(p)
}

func TestCampaignPauseDuringRequest(t *testing.T) {
	for _, kind := range []string{"text", "upload", "comment"} {
		t.Run(kind, func(t *testing.T) {
			f := newCampaignFixture(t, "active")
			req := httptest.NewRequest("POST", "/", strings.NewReader(`{"title":"Garden update","type":"text_post","content":"New plots are available"}`))
			handler := f.assets.CreateTextAsset
			if kind == "upload" {
				req = assetUploadRequest(t, "")
				handler = f.assets.UploadAsset
			}
			if kind == "comment" {
				req = httptest.NewRequest("POST", "/", strings.NewReader(`{"body":"A comment"}`))
				handler = f.comments.Create
			}
			req.Body = &pauseBody{req.Body, func() {
				_, err := f.db.Database.Collection("campaigns").UpdateByID(t.Context(), f.campaign, bson.M{"$set": bson.M{"status": "paused"}})
				if err != nil {
					t.Fatal(err)
				}
			}}
			f.check(t, handler, req, "jwt", 409)
			for _, name := range []string{"campaign_assets", "campaign_comments"} {
				if n, err := f.db.Database.Collection(name).CountDocuments(t.Context(), bson.M{}); err != nil || n != 1 {
					t.Errorf("%s count %d: %v", name, n, err)
				}
			}
			if files, err := os.ReadDir(f.assets.dataDir); err != nil || len(files) != 0 {
				t.Error("unexpected upload files", err)
			}
		})
	}
}

type pauseAfterCopy struct {
	AssetCampaignStore
	dir string
}

func (s pauseAfterCopy) GetByID(ctx context.Context, id string) (*models.Campaign, error) {
	files, err := filepath.Glob(filepath.Join(s.dir, id, "*", "*"))
	if err != nil {
		return nil, err
	}
	if len(files) > 0 {
		return s.Update(ctx, id, bson.M{"status": models.CampaignStatusPaused})
	}
	return s.AssetCampaignStore.GetByID(ctx, id)
}

func TestPausedUploadRemovesStagedFile(t *testing.T) {
	f := newCampaignFixture(t, "active")
	f.assets.campaigns = pauseAfterCopy{f.assets.campaigns, f.assets.dataDir}
	f.check(t, f.assets.UploadAsset, assetUploadRequest(t, ""), "jwt", 409)
	if entries, err := os.ReadDir(filepath.Join(f.assets.dataDir, f.campaign.Hex())); err != nil || len(entries) != 0 {
		t.Error("expected an empty campaign directory after cleanup", err)
	}
	if n, err := f.db.Database.Collection("campaign_assets").CountDocuments(t.Context(), bson.M{}); err != nil || n != 1 {
		t.Errorf("asset count %d: %v", n, err)
	}
}
