package handlers

import (
	"context"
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

type mockAssetStore struct {
	asset             *models.CampaignAsset
	getErr            error
	downloadCountedID string
	deletedID         string
}

func (m *mockAssetStore) Create(_ context.Context, _ *models.CampaignAsset) error { return nil }
func (m *mockAssetStore) GetByID(_ context.Context, _ string) (*models.CampaignAsset, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	return m.asset, nil
}
func (m *mockAssetStore) List(_ context.Context, _ repository.AssetListOpts) ([]models.CampaignAsset, int64, error) {
	return nil, 0, nil
}
func (m *mockAssetStore) Update(_ context.Context, _ string, _ bson.M) (*models.CampaignAsset, error) {
	return m.asset, nil
}
func (m *mockAssetStore) Delete(_ context.Context, id string) error {
	m.deletedID = id
	return nil
}
func (m *mockAssetStore) IncrementDownload(_ context.Context, id string) error {
	m.downloadCountedID = id
	return nil
}
func (m *mockAssetStore) IncrementShare(_ context.Context, _ string, _ string) error { return nil }
func (m *mockAssetStore) GetVote(_ context.Context, _, _ string) (*models.AssetVote, error) {
	return nil, nil
}
func (m *mockAssetStore) SetVote(_ context.Context, _, _ string, _ int) error { return nil }
func (m *mockAssetStore) CountByCampaign(_ context.Context, _ string) (int64, error) {
	return 0, nil
}
func (m *mockAssetStore) GetBatchVotes(_ context.Context, _ []string, _ string) (map[string]int, error) {
	return map[string]int{}, nil
}

type mockAssetCampaignStore struct {
	incrCampaignID string
}

func (m *mockAssetCampaignStore) GetByID(_ context.Context, _ string) (*models.Campaign, error) {
	return nil, nil
}
func (m *mockAssetCampaignStore) Update(_ context.Context, _ string, _ bson.M) (*models.Campaign, error) {
	return nil, nil
}
func (m *mockAssetCampaignStore) IncrMetric(_ context.Context, id string, _ string, _ int) error {
	m.incrCampaignID = id
	return nil
}
func (m *mockAssetCampaignStore) RecalcTrending(_ context.Context, _ string) error { return nil }

func newTestAssetHandler(assets AssetStore, campaigns AssetCampaignStore, dataDir string) *AssetHandler {
	h := NewAssetHandler(assets, campaigns, nil, nil, nil, zap.NewNop())
	h.dataDir = dataDir
	return h
}

func TestResolveAssetFilePath_SanitizesTraversal(t *testing.T) {
	baseDir := t.TempDir()
	campaignID := bson.NewObjectID()
	assetID := bson.NewObjectID()

	t.Run("normal filename stays inside asset dir", func(t *testing.T) {
		asset := &models.CampaignAsset{
			ID:         assetID,
			CampaignID: campaignID,
			FileName:   "flyer.pdf",
		}
		filePath, safeName, err := resolveAssetFilePath(baseDir, asset)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if safeName != "flyer.pdf" {
			t.Errorf("expected safeName flyer.pdf, got %q", safeName)
		}
		expected := filepath.Join(baseDir, campaignID.Hex(), assetID.Hex(), "flyer.pdf")
		if filePath != expected {
			t.Errorf("expected %q, got %q", expected, filePath)
		}
	})

	t.Run("unix path traversal stripped to basename inside asset dir", func(t *testing.T) {
		asset := &models.CampaignAsset{
			ID:         assetID,
			CampaignID: campaignID,
			FileName:   "../../../etc/passwd",
		}
		filePath, safeName, err := resolveAssetFilePath(baseDir, asset)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if safeName != "passwd" {
			t.Errorf("expected basename passwd, got %q", safeName)
		}
		expectedDir := filepath.Join(baseDir, campaignID.Hex(), assetID.Hex())
		if !strings.HasPrefix(filePath, expectedDir+string(os.PathSeparator)) {
			t.Errorf("path %q escaped asset dir %q", filePath, expectedDir)
		}
	})

	t.Run("windows path traversal stripped to basename inside asset dir", func(t *testing.T) {
		asset := &models.CampaignAsset{
			ID:         assetID,
			CampaignID: campaignID,
			FileName:   `..\..\secret.txt`,
		}
		filePath, safeName, err := resolveAssetFilePath(baseDir, asset)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if safeName != "secret.txt" {
			t.Errorf("expected basename secret.txt, got %q", safeName)
		}
		expectedDir := filepath.Join(baseDir, campaignID.Hex(), assetID.Hex())
		if !strings.HasPrefix(filePath, expectedDir+string(os.PathSeparator)) {
			t.Errorf("path %q escaped asset dir %q", filePath, expectedDir)
		}
	})

	t.Run("dotdot only filename rejected", func(t *testing.T) {
		asset := &models.CampaignAsset{
			ID:         assetID,
			CampaignID: campaignID,
			FileName:   "..",
		}
		if _, _, err := resolveAssetFilePath(baseDir, asset); err == nil {
			t.Fatal("expected error for '..' filename")
		}
	})
}

func TestAssetServeFile_RejectsCrossCampaignMismatch(t *testing.T) {
	baseDir := t.TempDir()
	realCampaignID := bson.NewObjectID()
	otherCampaignID := bson.NewObjectID()
	assetID := bson.NewObjectID()

	dir := filepath.Join(baseDir, realCampaignID.Hex(), assetID.Hex())
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "flyer.txt"), []byte("campaign asset content"), 0644); err != nil {
		t.Fatal(err)
	}

	store := &mockAssetStore{
		asset: &models.CampaignAsset{
			ID:         assetID,
			CampaignID: realCampaignID,
			FileName:   "flyer.txt",
		},
	}
	h := newTestAssetHandler(store, &mockAssetCampaignStore{}, baseDir)

	// Cross-campaign request must be rejected with 404
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/campaigns/"+otherCampaignID.Hex()+"/assets/"+assetID.Hex()+"/file", nil)
	c.Params = gin.Params{
		{Key: "id", Value: otherCampaignID.Hex()},
		{Key: "assetId", Value: assetID.Hex()},
	}
	h.ServeFile(c)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-campaign ServeFile, got %d; body: %s", w.Code, w.Body.String())
	}

	// Matching campaign succeeds
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest(http.MethodGet, "/api/campaigns/"+realCampaignID.Hex()+"/assets/"+assetID.Hex()+"/file", nil)
	c2.Params = gin.Params{
		{Key: "id", Value: realCampaignID.Hex()},
		{Key: "assetId", Value: assetID.Hex()},
	}
	h.ServeFile(c2)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200 for matching campaign ServeFile, got %d; body: %s", w2.Code, w2.Body.String())
	}
	if w2.Body.String() != "campaign asset content" {
		t.Errorf("unexpected file body: %q", w2.Body.String())
	}
}

func TestAssetDownload_RejectsCrossCampaignAndTraversal(t *testing.T) {
	baseDir := t.TempDir()
	realCampaignID := bson.NewObjectID()
	otherCampaignID := bson.NewObjectID()
	assetID := bson.NewObjectID()

	// Write a secret file outside the asset directory to ensure traversal cannot read it
	if err := os.WriteFile(filepath.Join(baseDir, "outside.txt"), []byte("secret-outside"), 0644); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(baseDir, realCampaignID.Hex(), assetID.Hex())
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "flyer.txt"), []byte("ok-download"), 0644); err != nil {
		t.Fatal(err)
	}

	t.Run("cross-campaign download rejected with 404", func(t *testing.T) {
		store := &mockAssetStore{
			asset: &models.CampaignAsset{
				ID:         assetID,
				CampaignID: realCampaignID,
				FileName:   "flyer.txt",
			},
		}
		campStore := &mockAssetCampaignStore{}
		h := newTestAssetHandler(store, campStore, baseDir)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/campaigns/"+otherCampaignID.Hex()+"/assets/"+assetID.Hex()+"/download", nil)
		c.Params = gin.Params{
			{Key: "id", Value: otherCampaignID.Hex()},
			{Key: "assetId", Value: assetID.Hex()},
		}
		h.Download(c)

		if w.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for cross-campaign Download, got %d", w.Code)
		}
		if store.downloadCountedID != "" || campStore.incrCampaignID != "" {
			t.Errorf("expected no download metrics incremented on cross-campaign mismatch")
		}
	})

	t.Run("traversal filename cannot read outside file", func(t *testing.T) {
		store := &mockAssetStore{
			asset: &models.CampaignAsset{
				ID:         assetID,
				CampaignID: realCampaignID,
				FileName:   "../../outside.txt",
			},
		}
		h := newTestAssetHandler(store, &mockAssetCampaignStore{}, baseDir)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/campaigns/"+realCampaignID.Hex()+"/assets/"+assetID.Hex()+"/download", nil)
		c.Params = gin.Params{
			{Key: "id", Value: realCampaignID.Hex()},
			{Key: "assetId", Value: assetID.Hex()},
		}
		h.Download(c)

		if w.Code != http.StatusNotFound {
			t.Fatalf("expected 404 when traversal basename does not exist in asset dir, got %d; body: %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "secret-outside") {
			t.Fatal("path traversal leaked file outside asset directory")
		}
	})

	t.Run("matching campaign download succeeds", func(t *testing.T) {
		store := &mockAssetStore{
			asset: &models.CampaignAsset{
				ID:         assetID,
				CampaignID: realCampaignID,
				FileName:   "flyer.txt",
			},
		}
		campStore := &mockAssetCampaignStore{}
		h := newTestAssetHandler(store, campStore, baseDir)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/campaigns/"+realCampaignID.Hex()+"/assets/"+assetID.Hex()+"/download", nil)
		c.Params = gin.Params{
			{Key: "id", Value: realCampaignID.Hex()},
			{Key: "assetId", Value: assetID.Hex()},
		}
		h.Download(c)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 for valid Download, got %d; body: %s", w.Code, w.Body.String())
		}
		if w.Body.String() != "ok-download" {
			t.Errorf("unexpected body: %q", w.Body.String())
		}
		if campStore.incrCampaignID != realCampaignID.Hex() {
			t.Errorf("expected campaign metric increment for %s, got %s", realCampaignID.Hex(), campStore.incrCampaignID)
		}
	})
}

func TestAssetGet_RejectsCrossCampaignMismatch(t *testing.T) {
	realCampaignID := bson.NewObjectID()
	otherCampaignID := bson.NewObjectID()
	assetID := bson.NewObjectID()

	store := &mockAssetStore{
		asset: &models.CampaignAsset{
			ID:         assetID,
			CampaignID: realCampaignID,
			Title:      "Test Asset",
		},
	}
	h := newTestAssetHandler(store, &mockAssetCampaignStore{}, t.TempDir())

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/campaigns/"+otherCampaignID.Hex()+"/assets/"+assetID.Hex(), nil)
	c.Params = gin.Params{
		{Key: "id", Value: otherCampaignID.Hex()},
		{Key: "assetId", Value: assetID.Hex()},
	}
	h.Get(c)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-campaign Get, got %d", w.Code)
	}
}

func TestAssetHandler_Delete_Authorization(t *testing.T) {
	owner := &models.User{ID: bson.NewObjectID(), Username: "owner", Role: "user"}
	other := &models.User{ID: bson.NewObjectID(), Username: "other", Role: "user"}
	admin := &models.User{ID: bson.NewObjectID(), Username: "admin", Role: "admin"}
	mod := &models.User{ID: bson.NewObjectID(), Username: "mod", Role: "moderator"}

	users := newMockAccountUserStore(owner, other, admin, mod)

	runDelete := func(t *testing.T, actorID bson.ObjectID) (int, string) {
		t.Helper()
		campaignID := bson.NewObjectID()
		assetID := bson.NewObjectID()
		store := &mockAssetStore{
			asset: &models.CampaignAsset{
				ID:         assetID,
				CampaignID: campaignID,
				Title:      "Campaign Flyer",
				CreatedBy:  owner.ID,
			},
		}
		h := NewAssetHandler(store, &mockAssetCampaignStore{}, users, nil, nil, zap.NewNop())
		h.dataDir = t.TempDir()

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(middleware.ContextUserID, actorID.Hex())
		c.Params = gin.Params{
			{Key: "id", Value: campaignID.Hex()},
			{Key: "assetId", Value: assetID.Hex()},
		}
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/campaigns/"+campaignID.Hex()+"/assets/"+assetID.Hex(), nil)

		h.Delete(c)
		return w.Code, store.deletedID
	}

	t.Run("non-owner regular user gets 403", func(t *testing.T) {
		code, deletedID := runDelete(t, other.ID)
		if code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", code)
		}
		if deletedID != "" {
			t.Errorf("expected asset not to be deleted, got %q", deletedID)
		}
	})

	t.Run("owner can delete own asset", func(t *testing.T) {
		code, deletedID := runDelete(t, owner.ID)
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d", code)
		}
		if deletedID == "" {
			t.Error("expected asset to be deleted")
		}
	})

	t.Run("admin can delete another user's asset", func(t *testing.T) {
		code, deletedID := runDelete(t, admin.ID)
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d", code)
		}
		if deletedID == "" {
			t.Error("expected asset to be deleted by admin")
		}
	})

	t.Run("moderator can delete another user's asset", func(t *testing.T) {
		code, deletedID := runDelete(t, mod.ID)
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d", code)
		}
		if deletedID == "" {
			t.Error("expected asset to be deleted by moderator")
		}
	})
}
