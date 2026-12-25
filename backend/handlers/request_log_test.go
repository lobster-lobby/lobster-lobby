package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
	"github.com/lobster-lobby/lobster-lobby/services"
)

type failingPollStore struct{}

func (failingPollStore) ListByPolicy(context.Context, bson.ObjectID) ([]models.Poll, error) {
	return nil, errors.New("db unavailable")
}
func (failingPollStore) Create(context.Context, *models.Poll) (*models.Poll, error) {
	return nil, errors.New("not implemented")
}
func (failingPollStore) GetByID(context.Context, bson.ObjectID) (*models.Poll, error) {
	return nil, errors.New("not implemented")
}
func (failingPollStore) Delete(context.Context, bson.ObjectID) error {
	return errors.New("not implemented")
}
func (failingPollStore) Vote(context.Context, bson.ObjectID, bson.ObjectID, []bson.ObjectID) (*models.Poll, error) {
	return nil, errors.New("not implemented")
}
func (failingPollStore) GetUserVote(context.Context, bson.ObjectID, bson.ObjectID) *models.PollVote {
	return nil
}

func TestHandlerLogIncludesRequestID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	core, logs := observer.New(zap.ErrorLevel)
	logger := zap.New(core)

	r := gin.New()
	r.Use(middleware.RequestID())

	h := NewPollsHandler(failingPollStore{}, nil, logger)
	r.GET("/api/policies/:id/polls", h.ListByPolicy)

	const wantReqID = "req-trace-abc123"
	policyID := bson.NewObjectID().Hex()
	req := httptest.NewRequest(http.MethodGet, "/api/policies/"+policyID+"/polls", nil)
	req.Header.Set(middleware.HeaderRequestID, wantReqID)
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500, got %d", w.Code)
	}
	if logs.Len() == 0 {
		t.Fatal("expected at least one error log entry from handler")
	}

	entry := logs.All()[0]
	gotReqID, ok := entry.ContextMap()["request_id"].(string)
	if !ok || gotReqID != wantReqID {
		t.Fatalf("expected handler log request_id=%q, got %q (fields=%v)", wantReqID, gotReqID, entry.ContextMap())
	}
}

func assertLogsDoNotContain(t *testing.T, logs *observer.ObservedLogs, forbidden ...string) {
	t.Helper()
	for _, entry := range logs.All() {
		serialized := fmt.Sprintf("%s %v", entry.Message, entry.ContextMap())
		for _, needle := range forbidden {
			if strings.Contains(serialized, needle) {
				t.Fatalf("log entry leaked %q: %s", needle, serialized)
			}
		}
	}
}

func TestRepresentativeLookupLogRedactsAddressAndKey(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const probeAddress = "12 Probe Street, Sample City"
	const probeKey = "TEST-CIVIC-PROBE-999"

	cases := []struct {
		name    string
		baseURL string
	}{
		{name: "unreachable civic endpoint", baseURL: "http://127.0.0.1:1"},
		{name: "malformed base url on request creation", baseURL: "://bad-url"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core, logs := observer.New(zap.ErrorLevel)
			logger := zap.New(core)

			civicSvc := services.NewRepresentativeServiceWithBaseURL(nil, probeKey, tc.baseURL)
			h := NewRepresentativeHandler(nil, nil, civicSvc, logger)

			r := gin.New()
			r.Use(middleware.RequestID())
			r.GET("/api/representatives", h.List)

			req := httptest.NewRequest(
				http.MethodGet,
				"/api/representatives?address="+url.QueryEscape(probeAddress),
				nil,
			)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusInternalServerError {
				t.Fatalf("expected status 500, got %d", w.Code)
			}
			if logs.Len() == 0 {
				t.Fatal("expected error log entry on civic lookup failure")
			}
			assertLogsDoNotContain(t, logs, probeAddress, url.QueryEscape(probeAddress), "Probe", probeKey)
		})
	}
}

type dupKeyAuthUserStore struct {
	*mockAuthUserStore
	createErr error
}

func (s *dupKeyAuthUserStore) Create(_ context.Context, _ *models.User) error {
	return s.createErr
}

type dupKeyAccountUserStore struct {
	*mockAccountUserStore
	updateErr error
}

func (s *dupKeyAccountUserStore) Update(_ context.Context, _ bson.ObjectID, _, _, _, _ string) error {
	return s.updateErr
}

func TestDuplicateKeyLogRedactsEmail(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const probeEmail = "probe-duplicate@example.test"
	dupErr := mongo.WriteException{
		WriteErrors: mongo.WriteErrors{{
			Code:    11000,
			Message: fmt.Sprintf(`E11000 duplicate key error collection: lobster_lobby.users index: email_1 dup key: { email: %q }`, probeEmail),
		}},
	}

	t.Run("auth register duplicate email", func(t *testing.T) {
		core, logs := observer.New(zap.ErrorLevel)
		logger := zap.New(core)

		store := &dupKeyAuthUserStore{
			mockAuthUserStore: newMockAuthUserStore(),
			createErr:         dupErr,
		}
		h := NewAuthHandler(store, nil, nil, "development")
		h.logger = logger

		r := gin.New()
		r.Use(middleware.RequestID())
		r.POST("/api/auth/register", h.Register)

		body := fmt.Sprintf(`{"username":"probe_user","email":%q,"password":"valid-password-123"}`, probeEmail)
		req := httptest.NewRequest(http.MethodPost, "/api/auth/register", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusInternalServerError {
			t.Fatalf("expected status 500, got %d (body=%s)", w.Code, w.Body.String())
		}
		if logs.Len() == 0 {
			t.Fatal("expected error log entry on register duplicate key")
		}
		if got, _ := logs.All()[0].ContextMap()["error"].(string); got != "duplicate key" {
			t.Fatalf("expected redacted error=%q, got %q", "duplicate key", got)
		}
		assertLogsDoNotContain(t, logs, probeEmail)
	})

	t.Run("user profile update duplicate email", func(t *testing.T) {
		core, logs := observer.New(zap.ErrorLevel)
		restore := zap.ReplaceGlobals(zap.New(core))
		t.Cleanup(restore)

		user := newSeededUser(t, "probe_updater", "original@example.test", "valid-password-123", "user")
		store := &dupKeyAccountUserStore{
			mockAccountUserStore: newMockAccountUserStore(user),
			updateErr:            dupErr,
		}
		h := NewUserHandler(store, nil)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		body := fmt.Sprintf(`{"email":%q}`, probeEmail)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/users/me", bytes.NewBufferString(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(middleware.ContextUserID, user.ID.Hex())

		h.UpdateProfile(c)

		if w.Code != http.StatusInternalServerError {
			t.Fatalf("expected status 500, got %d (body=%s)", w.Code, w.Body.String())
		}
		if logs.Len() == 0 {
			t.Fatal("expected error log entry on profile update duplicate key")
		}
		if got, _ := logs.All()[0].ContextMap()["error"].(string); got != "duplicate key" {
			t.Fatalf("expected redacted error=%q, got %q", "duplicate key", got)
		}
		assertLogsDoNotContain(t, logs, probeEmail)
	})
}
