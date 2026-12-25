package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
)

type mockDraftStore struct {
	drafts     map[bson.ObjectID]*models.Draft
	archivedID bson.ObjectID
}

func newMockDraftStore(seed ...*models.Draft) *mockDraftStore {
	m := &mockDraftStore{drafts: make(map[bson.ObjectID]*models.Draft)}
	for _, d := range seed {
		if d != nil {
			m.drafts[d.ID] = d
		}
	}
	return m
}

func (m *mockDraftStore) Create(_ context.Context, d *models.Draft) (*models.Draft, error) {
	return d, nil
}
func (m *mockDraftStore) ListByPolicy(_ context.Context, _ bson.ObjectID, _ string) ([]models.Draft, error) {
	return nil, nil
}
func (m *mockDraftStore) GetByID(_ context.Context, id bson.ObjectID) (*models.Draft, error) {
	d, ok := m.drafts[id]
	if !ok {
		return nil, errors.New("not found")
	}
	return d, nil
}
func (m *mockDraftStore) Update(_ context.Context, _ bson.ObjectID, _, _, _, _ string) (*models.Draft, error) {
	return nil, nil
}
func (m *mockDraftStore) Archive(_ context.Context, id bson.ObjectID) error {
	m.archivedID = id
	delete(m.drafts, id)
	return nil
}
func (m *mockDraftStore) ToggleEndorsement(_ context.Context, _, _ bson.ObjectID) (bool, error) {
	return false, nil
}
func (m *mockDraftStore) ListComments(_ context.Context, _ bson.ObjectID) ([]models.DraftComment, error) {
	return nil, nil
}
func (m *mockDraftStore) AddComment(_ context.Context, c *models.DraftComment) (*models.DraftComment, error) {
	return c, nil
}

func TestDraftsHandler_Delete_Authorization(t *testing.T) {
	owner := &models.User{ID: bson.NewObjectID(), Username: "owner", Role: "user"}
	other := &models.User{ID: bson.NewObjectID(), Username: "other", Role: "user"}
	admin := &models.User{ID: bson.NewObjectID(), Username: "admin", Role: "admin"}

	users := newMockAccountUserStore(owner, other, admin)

	runDelete := func(t *testing.T, actorID bson.ObjectID) (int, bson.ObjectID) {
		t.Helper()
		draft := &models.Draft{
			ID:       bson.NewObjectID(),
			Title:    "Draft Bill Section 1",
			AuthorID: owner.ID,
		}
		drafts := newMockDraftStore(draft)
		h := NewDraftsHandler(drafts, users, zap.NewNop())

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: draft.ID.Hex()}}
		c.Set(middleware.ContextUserID, actorID.Hex())
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/drafts/"+draft.ID.Hex(), nil)

		h.Delete(c)
		return w.Code, drafts.archivedID
	}

	t.Run("non-owner regular user gets 403", func(t *testing.T) {
		code, archivedID := runDelete(t, other.ID)
		if code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", code)
		}
		if !archivedID.IsZero() {
			t.Error("expected draft not to be archived")
		}
	})

	t.Run("owner can delete own draft", func(t *testing.T) {
		code, archivedID := runDelete(t, owner.ID)
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d", code)
		}
		if archivedID.IsZero() {
			t.Error("expected draft to be archived")
		}
	})

	t.Run("admin can delete another user's draft", func(t *testing.T) {
		code, archivedID := runDelete(t, admin.ID)
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d", code)
		}
		if archivedID.IsZero() {
			t.Error("expected draft to be archived by admin")
		}
	})
}
