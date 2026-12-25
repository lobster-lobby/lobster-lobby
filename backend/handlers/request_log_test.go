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
	"go.uber.org/zap/zaptest/observer"

	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/models"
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
