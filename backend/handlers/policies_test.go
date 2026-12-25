package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/repository"
)

type mockPolicyStore struct {
	policies  map[bson.ObjectID]*models.Policy
	deletedID bson.ObjectID
}

func newMockPolicyStore(seed ...*models.Policy) *mockPolicyStore {
	m := &mockPolicyStore{policies: make(map[bson.ObjectID]*models.Policy)}
	for _, p := range seed {
		if p != nil {
			m.policies[p.ID] = p
		}
	}
	return m
}

func (m *mockPolicyStore) Create(_ context.Context, _ *models.Policy) error { return nil }
func (m *mockPolicyStore) FindByID(_ context.Context, id bson.ObjectID) (*models.Policy, error) {
	return m.policies[id], nil
}
func (m *mockPolicyStore) FindBySlug(_ context.Context, _ string) (*models.Policy, error) {
	return nil, nil
}
func (m *mockPolicyStore) Update(_ context.Context, _ bson.ObjectID, _ bson.M) error { return nil }
func (m *mockPolicyStore) Delete(_ context.Context, id bson.ObjectID) error {
	m.deletedID = id
	delete(m.policies, id)
	return nil
}
func (m *mockPolicyStore) List(_ context.Context, _ repository.PolicyListOpts) ([]models.Policy, int64, error) {
	return nil, 0, nil
}
func (m *mockPolicyStore) IncrementEngagement(_ context.Context, _ bson.ObjectID, _ string) error {
	return nil
}
func (m *mockPolicyStore) AddLinkedPolicy(_ context.Context, _, _ bson.ObjectID) error { return nil }
func (m *mockPolicyStore) GenerateSlug(_ context.Context, title string) (string, error) {
	return title, nil
}

func TestPolicyHandler_Delete_Authorization(t *testing.T) {
	owner := &models.User{ID: bson.NewObjectID(), Username: "owner", Role: "user"}
	other := &models.User{ID: bson.NewObjectID(), Username: "other", Role: "user"}
	admin := &models.User{ID: bson.NewObjectID(), Username: "admin", Role: "admin"}
	mod := &models.User{ID: bson.NewObjectID(), Username: "mod", Role: "moderator"}

	users := newMockAccountUserStore(owner, other, admin, mod)

	runDelete := func(t *testing.T, actorID bson.ObjectID) (int, bson.ObjectID) {
		t.Helper()
		policy := &models.Policy{
			ID:        bson.NewObjectID(),
			Title:     "Clean Water Act Update",
			CreatedBy: owner.ID,
		}
		policies := newMockPolicyStore(policy)
		h := NewPolicyHandler(policies, users, nil, zap.NewNop(), nil, nil)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: policy.ID.Hex()}}
		c.Set(middleware.ContextUserID, actorID.Hex())
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/policies/"+policy.ID.Hex(), nil)

		h.Delete(c)
		return w.Code, policies.deletedID
	}

	t.Run("non-owner regular user gets 403", func(t *testing.T) {
		code, deletedID := runDelete(t, other.ID)
		if code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", code)
		}
		if !deletedID.IsZero() {
			t.Error("expected policy not to be deleted")
		}
	})

	t.Run("owner can delete own policy", func(t *testing.T) {
		code, deletedID := runDelete(t, owner.ID)
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d", code)
		}
		if deletedID.IsZero() {
			t.Error("expected policy to be deleted")
		}
	})

	t.Run("admin can delete another user's policy", func(t *testing.T) {
		code, deletedID := runDelete(t, admin.ID)
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d", code)
		}
		if deletedID.IsZero() {
			t.Error("expected policy to be deleted by admin")
		}
	})

	t.Run("moderator can delete another user's policy", func(t *testing.T) {
		code, deletedID := runDelete(t, mod.ID)
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d", code)
		}
		if deletedID.IsZero() {
			t.Error("expected policy to be deleted by moderator")
		}
	})
}
