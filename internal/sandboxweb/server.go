package sandboxweb

import (
	"embed"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/rogersau/dayz-behaviour/internal/explorer"
	"github.com/rogersau/dayz-behaviour/internal/review"
	"github.com/rogersau/dayz-behaviour/internal/simulator"
)

//go:embed static/*
var staticFiles embed.FS

type Server struct {
	mu      sync.RWMutex
	result  *simulator.Result
	reviewH http.Handler
	mux     *http.ServeMux
}

func New(initial *simulator.Result) (*Server, error) {
	if initial == nil {
		var err error
		initial, err = simulator.Run(simulator.DefaultConfig())
		if err != nil {
			return nil, err
		}
	}
	if initial.Explorer == nil || initial.Review == nil {
		return nil, errors.New("simulation result must include explorer and review repositories")
	}
	revAPI, err := review.NewAPI(initial.Review, "")
	if err != nil {
		return nil, err
	}
	s := &Server{
		result:  initial,
		reviewH: revAPI.Handler(),
		mux:     http.NewServeMux(),
	}
	s.routes()
	return s, nil
}

func (s *Server) Handler() http.Handler {
	return securityHeaders(s.mux)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "mode": "synthetic-sandbox"})
	})
	s.mux.HandleFunc("GET /{$}", s.asset("static/index.html", "text/html; charset=utf-8"))
	s.mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("GET /assets/sandbox.css", s.asset("static/sandbox.css", "text/css; charset=utf-8"))
	s.mux.HandleFunc("GET /assets/canvas.js", s.asset("static/canvas.js", "text/javascript; charset=utf-8"))
	s.mux.HandleFunc("GET /assets/sandbox.js", s.asset("static/sandbox.js", "text/javascript; charset=utf-8"))

	s.mux.HandleFunc("GET /api/sandbox/state", s.getState)
	s.mux.HandleFunc("POST /api/sandbox/replay", s.runReplay)
	s.mux.HandleFunc("GET /api/sandbox/incidents/{id}", s.getIncidentDetail)
	s.mux.HandleFunc("GET /api/sandbox/dispositions", s.listDispositions)
	s.mux.HandleFunc("GET /api/sandbox/export", s.exportBatches)

	s.mux.HandleFunc("GET /v1/explore/sessions", s.exploreSessions)
	s.mux.HandleFunc("GET /v1/explore/timeline", s.exploreTimeline)
	s.mux.HandleFunc("/v1/", s.delegateReviewAPI)
}

func (s *Server) asset(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		contents, err := staticFiles.ReadFile(name)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(contents)
	}
}

func (s *Server) snapshot() (*simulator.Result, http.Handler) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.result, s.reviewH
}

type stateResponse struct {
	Mode             string                        `json:"mode"`
	Config           simulator.Config              `json:"config"`
	SimulatorVersion string                        `json:"simulator_version"`
	Scenarios        []simulator.ScenarioInfo      `json:"scenarios"`
	DataQuality      simulator.DataQuality         `json:"data_quality"`
	NegativeControls any                           `json:"negative_controls"`
	AlgorithmRun     review.AlgorithmRun           `json:"algorithm_run"`
	Candidates       []simulator.CandidateAnalysis `json:"candidates"`
	Incidents        []simulator.IncidentSummary   `json:"incidents"`
	Cases            []review.Case                 `json:"cases"`
	Dispositions     []review.Disposition          `json:"dispositions"`
}

func (s *Server) buildStateResponse(res *simulator.Result) stateResponse {
	summaries := make([]simulator.IncidentSummary, 0, len(res.Incidents))
	for _, inc := range res.Incidents {
		summaries = append(summaries, inc.Summary)
	}
	return stateResponse{
		Mode:             "SYNTHETIC_SANDBOX",
		Config:           res.Config,
		SimulatorVersion: res.SimulatorVersion,
		Scenarios:        simulator.Scenarios(),
		DataQuality:      res.DataQuality,
		NegativeControls: res.NegativeControls,
		AlgorithmRun:     res.AlgorithmRun,
		Candidates:       res.Candidates,
		Incidents:        summaries,
		Cases:            res.Review.ListCases(),
		Dispositions:     res.Review.ListDispositions(""),
	}
}

func (s *Server) getState(w http.ResponseWriter, _ *http.Request) {
	res, _ := s.snapshot()
	writeJSON(w, http.StatusOK, s.buildStateResponse(res))
}

func (s *Server) runReplay(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	req := simulator.DefaultConfig()
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid replay configuration: " + err.Error()})
		return
	}
	res, err := simulator.Run(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	revAPI, err := review.NewAPI(res.Review, "")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not initialize review API"})
		return
	}
	s.mu.Lock()
	s.result = res
	s.reviewH = revAPI.Handler()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, s.buildStateResponse(res))
}

func (s *Server) getIncidentDetail(w http.ResponseWriter, r *http.Request) {
	res, _ := s.snapshot()
	id := r.PathValue("id")
	detail, ok := res.IncidentIndex[id]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "incident not found"})
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) listDispositions(w http.ResponseWriter, r *http.Request) {
	res, _ := s.snapshot()
	caseID := strings.TrimSpace(r.URL.Query().Get("case_id"))
	writeJSON(w, http.StatusOK, map[string]any{
		"dispositions": res.Review.ListDispositions(caseID),
		"cases":        res.Review.ListCases(),
	})
}

func (s *Server) exportBatches(w http.ResponseWriter, _ *http.Request) {
	res, _ := s.snapshot()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="synthetic-telemetry-batches.json"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(map[string]any{
		"simulator_version": res.SimulatorVersion,
		"synthetic_notice":  "Strictly synthetic telemetry batches; zero real player PII.",
		"config":            res.Config,
		"batches":           res.Batches,
	})
}

func (s *Server) exploreSessions(w http.ResponseWriter, r *http.Request) {
	res, _ := s.snapshot()
	limit, ok := parseInt(r.URL.Query().Get("limit"), 100)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be numeric"})
		return
	}
	values, err := res.Explorer.ListSessions(r.Context(), explorer.SessionQuery{
		ServerID: r.URL.Query().Get("server"),
		Search:   r.URL.Query().Get("search"),
		Limit:    limit,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "timeline repository unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": values})
}

func (s *Server) exploreTimeline(w http.ResponseWriter, r *http.Request) {
	res, _ := s.snapshot()
	query := explorer.TimelineQuery{PlayerSessionID: r.URL.Query().Get("player_session_id")}
	var ok bool
	query.Limit, ok = parseInt(r.URL.Query().Get("limit"), 1000)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be numeric"})
		return
	}
	if query.FromMS, ok = parseOptionalInt64(r.URL.Query().Get("from_ms")); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "from_ms must be numeric"})
		return
	}
	if query.ToMS, ok = parseOptionalInt64(r.URL.Query().Get("to_ms")); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "to_ms must be numeric"})
		return
	}
	value, err := res.Explorer.Timeline(r.Context(), query)
	if errors.Is(err, explorer.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "player session not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "timeline repository unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, value)
}

func (s *Server) delegateReviewAPI(w http.ResponseWriter, r *http.Request) {
	_, handler := s.snapshot()
	handler.ServeHTTP(w, r)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func parseInt(value string, fallback int) (int, bool) {
	if value == "" {
		return fallback, true
	}
	parsed, err := strconv.Atoi(value)
	return parsed, err == nil
}

func parseOptionalInt64(value string) (*int64, bool) {
	if value == "" {
		return nil, true
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	return &parsed, err == nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
