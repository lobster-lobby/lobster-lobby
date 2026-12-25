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

type mockPollStore struct {
	polls     map[bson.ObjectID]*models.Poll
	deletedID bson.ObjectID
}

func newMockPollStore(seed ...*models.Poll) *mockPollStore {
	m := &mockPollStore{polls: make(map[bson.ObjectID]*models.Poll)}
	for _, p := range seed {
		if p != nil {
			m.polls[p.ID] = p
		}
	}
	return m
}

func (m *mockPollStore) Create(_ context.Context, p *models.Poll) (*models.Poll, error) {
	return p, nil
}
func (m *mockPollStore) ListByPolicy(_ context.Context, _ bson.ObjectID) ([]models.Poll, error) {
	return nil, nil
}
func (m *mockPollStore) GetByID(_ context.Context, id bson.ObjectID) (*models.Poll, error) {
	p, ok := m.polls[id]
	if !ok {
		return nil, errors.New("not found")
	}
	return p, nil
}
func (m *mockPollStore) Delete(_ context.Context, id bson.ObjectID) error {
	m.deletedID = id
	delete(m.polls, id)
	return nil
}
func (m *mockPollStore) Vote(_ context.Context, _, _ bson.ObjectID, _ []bson.ObjectID) (*models.Poll, error) {
	return nil, nil
}

func TestPollsHandler_Delete_Authorization(t *testing.T) {
	owner := &models.User{ID: bson.NewObjectID(), Username: "owner", Role: "user"}
	other := &models.User{ID: bson.NewObjectID(), Username: "other", Role: "user"}
	admin := &models.User{ID: bson.NewObjectID(), Username: "admin", Role: "admin"}

	users := newMockAccountUserStore(owner, other, admin)

	runDelete := func(t *testing.T, actorID bson.ObjectID) (int, bson.ObjectID) {
		t.Helper()
		poll := &models.Poll{
			ID:       bson.NewObjectID(),
			Question: "Should we adopt this amendment?",
			AuthorID: owner.ID,
		}
		polls := newMockPollStore(poll)
		h := NewPollsHandler(polls, users, zap.NewNop())

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: poll.ID.Hex()}}
		c.Set(middleware.ContextUserID, actorID.Hex())
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/polls/"+poll.ID.Hex(), nil)

		h.Delete(c)
		return w.Code, polls.deletedID
	}

	t.Run("non-owner regular user gets 403", func(t *testing.T) {
		code, deletedID := runDelete(t, other.ID)
		if code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", code)
		}
		if !deletedID.IsZero() {
			t.Error("expected poll not to be deleted")
		}
	})

	t.Run("owner can delete own poll", func(t *testing.T) {
		code, deletedID := runDelete(t, owner.ID)
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d", code)
		}
		if deletedID.IsZero() {
			t.Error("expected poll to be deleted")
		}
	})

	t.Run("admin can delete another user's poll", func(t *testing.T) {
		code, deletedID := runDelete(t, admin.ID)
		if code != http.StatusOK {
			t.Fatalf("expected 200, got %d", code)
		}
		if deletedID.IsZero() {
			t.Error("expected poll to be deleted by admin")
		}
	})
}
