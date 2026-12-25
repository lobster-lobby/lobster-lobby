package handlers

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
)

type mockAccountUserStore struct {
	users     map[bson.ObjectID]*models.User
	deletedID bson.ObjectID
}

func newMockAccountUserStore(seed ...*models.User) *mockAccountUserStore {
	m := &mockAccountUserStore{users: make(map[bson.ObjectID]*models.User)}
	for _, u := range seed {
		if u != nil {
			m.users[u.ID] = u
		}
	}
	return m
}

func (m *mockAccountUserStore) FindByUsername(_ context.Context, username string) (*models.User, error) {
	for _, u := range m.users {
		if u.Username == username {
			return u, nil
		}
	}
	return nil, nil
}

func (m *mockAccountUserStore) FindByEmail(_ context.Context, email string) (*models.User, error) {
	for _, u := range m.users {
		if u.Email == email {
			return u, nil
		}
	}
	return nil, nil
}

func (m *mockAccountUserStore) FindByID(_ context.Context, id bson.ObjectID) (*models.User, error) {
	return m.users[id], nil
}

func (m *mockAccountUserStore) Update(_ context.Context, _ bson.ObjectID, _, _, _, _ string) error {
	return nil
}

func (m *mockAccountUserStore) UpdatePassword(_ context.Context, _ bson.ObjectID, _ string) error {
	return nil
}

func (m *mockAccountUserStore) Delete(_ context.Context, id bson.ObjectID) error {
	m.deletedID = id
	delete(m.users, id)
	return nil
}

func TestUserHandler_DeleteAccount(t *testing.T) {
	user := newSeededUser(t, "delete_me", "delete@example.com", "my-secret-pass", "user")

	t.Run("returns 401 when unauthenticated", func(t *testing.T) {
		store := newMockAccountUserStore(user)
		h := NewUserHandler(store, nil)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/users/me", bytes.NewBufferString(`{"password":"my-secret-pass"}`))
		c.Request.Header.Set("Content-Type", "application/json")

		h.DeleteAccount(c)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", w.Code)
		}
		if !store.deletedID.IsZero() {
			t.Error("expected user not to be deleted")
		}
	})

	t.Run("returns 400 when password is missing", func(t *testing.T) {
		store := newMockAccountUserStore(user)
		h := NewUserHandler(store, nil)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(middleware.ContextUserID, user.ID.Hex())
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/users/me", bytes.NewBufferString(`{}`))
		c.Request.Header.Set("Content-Type", "application/json")

		h.DeleteAccount(c)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
		if !store.deletedID.IsZero() {
			t.Error("expected user not to be deleted")
		}
	})

	t.Run("returns 401 when password is incorrect", func(t *testing.T) {
		store := newMockAccountUserStore(user)
		h := NewUserHandler(store, nil)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(middleware.ContextUserID, user.ID.Hex())
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/users/me", bytes.NewBufferString(`{"password":"wrong-password"}`))
		c.Request.Header.Set("Content-Type", "application/json")

		h.DeleteAccount(c)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d; body: %s", w.Code, w.Body.String())
		}
		if !store.deletedID.IsZero() {
			t.Error("expected user not to be deleted on wrong password")
		}
	})

	t.Run("returns 404 when user does not exist", func(t *testing.T) {
		store := newMockAccountUserStore()
		h := NewUserHandler(store, nil)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(middleware.ContextUserID, bson.NewObjectID().Hex())
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/users/me", bytes.NewBufferString(`{"password":"my-secret-pass"}`))
		c.Request.Header.Set("Content-Type", "application/json")

		h.DeleteAccount(c)

		if w.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", w.Code)
		}
	})

	t.Run("deletes account when password is correct", func(t *testing.T) {
		store := newMockAccountUserStore(user)
		h := NewUserHandler(store, nil)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(middleware.ContextUserID, user.ID.Hex())
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/users/me", bytes.NewBufferString(`{"password":"my-secret-pass"}`))
		c.Request.Header.Set("Content-Type", "application/json")

		h.DeleteAccount(c)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d; body: %s", w.Code, w.Body.String())
		}
		if store.deletedID != user.ID {
			t.Errorf("expected deletedID %s, got %s", user.ID.Hex(), store.deletedID.Hex())
		}
	})
}
