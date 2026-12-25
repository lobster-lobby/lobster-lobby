package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/lobster-lobby/lobster-lobby/models"
)

type mockAdminUserStore struct {
	users map[bson.ObjectID]*models.User
}

func (m *mockAdminUserStore) FindByID(_ context.Context, id bson.ObjectID) (*models.User, error) {
	return m.users[id], nil
}

func TestRequireAdmin(t *testing.T) {
	regularID := bson.NewObjectID()
	modID := bson.NewObjectID()
	adminID := bson.NewObjectID()

	store := &mockAdminUserStore{
		users: map[bson.ObjectID]*models.User{
			regularID: {ID: regularID, Username: "regular", Role: "user"},
			modID:     {ID: modID, Username: "mod", Role: "moderator"},
			adminID:   {ID: adminID, Username: "admin", Role: "admin"},
		},
	}

	runRequest := func(userIDVal string, setUserID bool) int {
		r := gin.New()
		r.GET("/admin", func(c *gin.Context) {
			if setUserID {
				c.Set(ContextUserID, userIDVal)
			}
			c.Next()
		}, RequireAdmin(store), func(c *gin.Context) {
			c.Status(http.StatusOK)
		})

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin", nil))
		return w.Code
	}

	t.Run("missing userID in context returns 401", func(t *testing.T) {
		if code := runRequest("", false); code != http.StatusUnauthorized {
			t.Errorf("expected 401, got %d", code)
		}
	})

	t.Run("invalid userID hex returns 401", func(t *testing.T) {
		if code := runRequest("not-an-objectid", true); code != http.StatusUnauthorized {
			t.Errorf("expected 401, got %d", code)
		}
	})

	t.Run("unknown user returns 401", func(t *testing.T) {
		if code := runRequest(bson.NewObjectID().Hex(), true); code != http.StatusUnauthorized {
			t.Errorf("expected 401, got %d", code)
		}
	})

	t.Run("non-admin user returns 403", func(t *testing.T) {
		if code := runRequest(regularID.Hex(), true); code != http.StatusForbidden {
			t.Errorf("expected 403 for regular user, got %d", code)
		}
		if code := runRequest(modID.Hex(), true); code != http.StatusForbidden {
			t.Errorf("expected 403 for moderator, got %d", code)
		}
	})

	t.Run("admin user succeeds with 200", func(t *testing.T) {
		if code := runRequest(adminID.Hex(), true); code != http.StatusOK {
			t.Errorf("expected 200 for admin user, got %d", code)
		}
	})
}
