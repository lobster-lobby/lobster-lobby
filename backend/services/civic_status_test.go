package services

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestCivicFailureLogsOnlyStatus(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	t.Cleanup(zap.ReplaceGlobals(zap.New(core)))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private response", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	svc := NewRepresentativeServiceWithBaseURL(nil, "test", server.URL)
	results, err := svc.LookupByAddress(t.Context(), "sample address")
	if err != nil || results == nil || len(results) != 0 {
		t.Fatal("expected an empty result without an error")
	}
	entries := logs.All()
	if len(entries) != 1 || entries[0].Level != zap.WarnLevel || entries[0].Message != "Civic API returned a non-200 response" {
		t.Fatal("expected one Civic status warning")
	}
	fields := entries[0].ContextMap()
	if len(fields) != 1 || fields["status"] != int64(http.StatusServiceUnavailable) {
		t.Fatal("only the response status should be logged")
	}
}
