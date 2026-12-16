package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// (2.0.17) a dashboard click gets its AI call even with the game closed
func TestDashboardClickBypassesGate(t *testing.T) {
	var got error = errGameIdle
	h := dashboardManual(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = aiGate("Bio") }))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/character/generate", nil))
	if got != nil {
		t.Fatalf("dashboard POST was gated: %v", got)
	}
}
