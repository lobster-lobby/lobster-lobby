package handlers

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"

	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
)

func assetUploadRequest(t *testing.T, label string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for name, value := range map[string]string{"title": "Garden flyer", "type": "flyer", "aiGenerated": label} {
		if value == "" {
			continue
		}
		if err := w.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	f, err := w.CreateFormFile("file", "garden.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte("%PDF-1.4\n%%EOF\n")); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/upload", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req
}

func TestAssetLabel(t *testing.T) {
	db := campaignTestDB(t)
	campaign := bson.NewObjectID()
	if _, err := db.Database.Collection("campaigns").InsertOne(t.Context(), bson.M{"_id": campaign, "status": "active"}); err != nil {
		t.Fatal(err)
	}
	assets := repository.NewAssetRepository(db)
	h := NewAssetHandler(assets, repository.NewCampaignRepository(db), repository.NewUserRepository(db), nil, nil, zap.NewNop())
	h.dataDir = t.TempDir()
	for _, tc := range []struct {
		name, account, identity, method string
		declared                        string
		want                            bool
	}{
		{"agent", "agent", "agent", "jwt", "false", true},
		{"agent account", "agent", "human", "jwt", "false", true},
		{"agent identity", "human", "agent", "jwt", "false", true},
		{"api key", "human", "human", "apikey", "false", true},
		{"human", "human", "human", "jwt", "false", false},
		{"agent omitted", "agent", "agent", "jwt", "", true},
		{"api key omitted", "human", "agent", "apikey", "", true},
		{"human omitted", "human", "human", "jwt", "", false},
		{"human disclosed", "human", "human", "jwt", "true", true},
	} {
		uid := bson.NewObjectID()
		if _, err := db.Database.Collection("users").InsertOne(t.Context(), bson.M{"_id": uid, "type": tc.account}); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"text", "upload"} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Params = gin.Params{{Key: "id", Value: campaign.Hex()}}
				c.Set(middleware.ContextUserID, uid.Hex())
				c.Set(middleware.ContextUserType, tc.identity)
				c.Set(middleware.ContextAuthMethod, tc.method)
				if kind == "upload" {
					c.Request = assetUploadRequest(t, tc.declared)
					h.UploadAsset(c)
				} else {
					body := `{"title":"Garden update","type":"text_post","content":"New plots are available"`
					if tc.declared != "" {
						body += `,"aiGenerated":` + tc.declared
					}
					body += "}"
					c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
					h.CreateTextAsset(c)
				}
				if w.Code != http.StatusCreated {
					t.Fatalf("create returned %d", w.Code)
				}
				var result struct {
					Asset models.CampaignAsset `json:"asset"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				stored, err := assets.GetByID(t.Context(), result.Asset.ID.Hex())
				if err != nil || stored == nil {
					t.Fatalf("missing asset: %v", err)
				}
				if stored.AIGenerated != tc.want || result.Asset.AIGenerated != tc.want {
					t.Errorf("stored %t, returned %t, want %t", stored.AIGenerated, result.Asset.AIGenerated, tc.want)
				}
			})
		}
	}
}
