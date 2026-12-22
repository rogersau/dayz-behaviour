package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rogersau/dayz-behaviour/internal/simulator"
)

func TestBuildHandlerSyntheticAndRawDir(t *testing.T) {
	handler, summary, err := buildHandler(simulator.ScenarioMixedCohort, 42, 4, 10, "")
	if err != nil {
		t.Fatalf("build synthetic handler: %v", err)
	}
	if !strings.Contains(summary, "candidates=4") {
		t.Fatalf("unexpected summary: %s", summary)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d", rec.Code)
	}

	// Verify loading from raw batch directory produced by simulator.
	res, err := simulator.Run(simulator.DefaultConfig())
	if err != nil {
		t.Fatalf("simulator run: %v", err)
	}
	rawDir := t.TempDir()
	if _, err := simulator.WriteRawBatches(rawDir, res.Batches); err != nil {
		t.Fatalf("write raw batches: %v", err)
	}
	rawHandler, _, err := buildHandler(simulator.ScenarioMixedCohort, 42, 4, 10, rawDir)
	if err != nil {
		t.Fatalf("build raw-dir handler: %v", err)
	}
	rec = httptest.NewRecorder()
	rawHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sandbox/state", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "synth_alpha_hidden") {
		t.Fatalf("raw-dir state status = %d", rec.Code)
	}
}
