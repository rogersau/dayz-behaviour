package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/rogersau/dayz-behaviour/internal/replay"
	"github.com/rogersau/dayz-behaviour/internal/sandboxweb"
	"github.com/rogersau/dayz-behaviour/internal/simulator"
	"github.com/rogersau/dayz-behaviour/pkg/schema"
)

func main() {
	addr := flag.String("addr", envOrDefault("DBA_SANDBOX_ADDR", "127.0.0.1:8084"), "listen address (loopback recommended)")
	scenario := flag.String("scenario", simulator.ScenarioMixedCohort, "initial synthetic replay scenario")
	seed := flag.Int64("seed", 42, "initial synthetic PRNG seed")
	sessions := flag.Int("sessions", 4, "sessions per synthetic player")
	trials := flag.Int("trials", 10, "trials per session")
	rawDir := flag.String("raw-dir", "", "optional immutable raw batch directory to load instead of generating on startup")
	flag.Parse()

	handler, summary, err := buildHandler(*scenario, *seed, *sessions, *trials, *rawDir)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("case-review sandbox listening on http://%s (%s)", *addr, summary)
	server := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Fatal(server.ListenAndServe())
}

func buildHandler(scenario string, seed int64, sessions, trials int, rawDir string) (http.Handler, string, error) {
	cfg := simulator.Config{
		Seed:                seed,
		Scenario:            scenario,
		SessionsPerPlayer:   sessions,
		TrialsPerSession:    trials,
		IncludeEventContext: true,
	}
	var (
		res *simulator.Result
		err error
	)
	if rawDir != "" {
		var batches []schema.Batch
		_, err = replay.Run(context.Background(), rawDir, replay.SinkFunc(func(_ context.Context, batch schema.Batch) error {
			batches = append(batches, batch)
			return nil
		}))
		if err != nil {
			return nil, "", fmt.Errorf("replay raw dir %q: %w", rawDir, err)
		}
		res, err = simulator.AnalyzeBatches(batches, cfg)
		if err != nil {
			return nil, "", fmt.Errorf("analyze raw batches: %w", err)
		}
	} else {
		res, err = simulator.Run(cfg)
		if err != nil {
			return nil, "", fmt.Errorf("run synthetic simulator: %w", err)
		}
	}
	srv, err := sandboxweb.New(res)
	if err != nil {
		return nil, "", err
	}
	summary := fmt.Sprintf("scenario=%s seed=%d candidates=%d observations=%d", res.Config.Scenario, res.Config.Seed, len(res.Candidates), res.DataQuality.ObservationCount)
	return srv.Handler(), summary, nil
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
