package sandboxweb

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/rogersau/dayz-behaviour/internal/simulator"
)

func TestSandboxUIServesStrictCSPAndAssets(t *testing.T) {
	srv, err := New(nil)
	if err != nil {
		t.Fatalf("new sandbox server: %v", err)
	}
	handler := srv.Handler()

	for _, tc := range []struct {
		path string
		want string
	}{
		{"/", "Case-Review Sandbox"},
		{"/assets/sandbox.css", "--green"},
		{"/assets/canvas.js", "SandboxCanvas"},
		{"/assets/sandbox.js", "/api/sandbox/replay"},
		{"/healthz", `"synthetic-sandbox"`},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", tc.path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s missing %q", tc.path, tc.want)
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if strings.Contains(csp, "unsafe-inline") || !strings.Contains(csp, "script-src 'self'") {
			t.Fatalf("%s unexpected CSP: %q", tc.path, csp)
		}
	}
}

func TestSandboxStateReplayIncidentDispositionAndExplorerAPIs(t *testing.T) {
	srv, err := New(nil)
	if err != nil {
		t.Fatalf("new sandbox server: %v", err)
	}
	handler := srv.Handler()

	// 1. Fetch initial sandbox state.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sandbox/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("state status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var st struct {
		Candidates []simulator.CandidateAnalysis `json:"candidates"`
		Incidents  []simulator.IncidentSummary   `json:"incidents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if len(st.Candidates) != 4 || len(st.Incidents) == 0 {
		t.Fatalf("unexpected initial state: candidates=%d incidents=%d", len(st.Candidates), len(st.Incidents))
	}

	// 2. Fetch detailed incident with event_context v1 & ray evidence.
	incID := st.Incidents[0].IncidentID
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sandbox/incidents/"+incID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("incident detail status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"event_context"`) {
		t.Fatalf("expected event_context in incident detail")
	}

	// 3. Submit a human review disposition via the standard review API route.
	caseID := st.Candidates[0].CaseID
	dispBody := `{"reviewer_id":"sandbox-reviewer","disposition":"ESCALATE_MANUAL_REVIEW","notes":"Synthetic review check"}`
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/review-cases/"+caseID+"/dispositions", strings.NewReader(dispBody)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("disposition status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Verify disposition persisted and updated case status.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sandbox/dispositions?case_id="+caseID, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ESCALATE_MANUAL_REVIEW") {
		t.Fatalf("dispositions response = %d %s", rec.Code, rec.Body.String())
	}

	// 4. Query explorer sessions & timeline.
	sessionID := st.Candidates[0].PlayerSessions[0]
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/explore/sessions?limit=100&search="+st.Candidates[0].PlayerID, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), sessionID) {
		t.Fatalf("explore sessions status = %d, missing %s", rec.Code, sessionID)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/explore/timeline?player_session_id="+sessionID, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "VISIBILITY_OBSERVATION") {
		t.Fatalf("explore timeline status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// 5. Trigger a live replay swap with a different scenario.
	replayPayload := []byte(`{"scenario":"audio-explained","seed":77,"sessions_per_player":4,"trials_per_session":9,"include_event_context":true}`)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/sandbox/replay", bytes.NewReader(replayPayload)))
	if rec.Code != http.StatusOK {
		t.Fatalf("replay status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "synth_bravo_audio") {
		t.Fatalf("expected synth_bravo_audio after audio-explained replay")
	}

	// 6. Export batches JSON.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sandbox/export", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"batches"`) {
		t.Fatalf("export status = %d", rec.Code)
	}
}

func TestSandboxConcurrentReadsAndReplays(t *testing.T) {
	srv, err := New(nil)
	if err != nil {
		t.Fatalf("new sandbox server: %v", err)
	}
	handler := srv.Handler()

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				body := []byte(`{"scenario":"baseline-null","seed":55,"sessions_per_player":3,"trials_per_session":6,"include_event_context":true}`)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/sandbox/replay", bytes.NewReader(body)))
				if rec.Code != http.StatusOK {
					t.Errorf("concurrent replay status = %d", rec.Code)
				}
			} else {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sandbox/state", nil))
				if rec.Code != http.StatusOK {
					t.Errorf("concurrent state status = %d", rec.Code)
				}
			}
		}(i)
	}
	wg.Wait()
}
