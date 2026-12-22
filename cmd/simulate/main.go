package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/rogersau/dayz-behaviour/internal/replay"
	"github.com/rogersau/dayz-behaviour/internal/simulator"
	"github.com/rogersau/dayz-behaviour/pkg/schema"
)

type cliSummary struct {
	SimulatorVersion string                        `json:"simulator_version"`
	Config           simulator.Config              `json:"config"`
	RawOutputDir     string                        `json:"raw_output_dir,omitempty"`
	BatchesWritten   int                           `json:"batches_written,omitempty"`
	ReplayVerified   bool                          `json:"replay_verified,omitempty"`
	DataQuality      simulator.DataQuality         `json:"data_quality"`
	AlgorithmRunID   string                        `json:"algorithm_run_id"`
	Candidates       []simulator.CandidateAnalysis `json:"candidates"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("simulate", flag.ContinueOnError)
	scenario := fs.String("scenario", simulator.ScenarioMixedCohort, "synthetic scenario preset (mixed-cohort, elevated-unexplained, audio-explained, baseline-null, insufficient-breadth)")
	seed := fs.Int64("seed", 42, "deterministic PRNG seed")
	serverID := fs.String("server-id", "synth-dayz-1pp-sandbox", "synthetic server identifier")
	mapID := fs.String("map-id", "chernarusplus", "map identifier")
	sessions := fs.Int("sessions", 4, "sessions per synthetic player")
	trials := fs.Int("trials", 10, "hidden and neutral trials per session")
	includeContext := fs.Bool("event-context", true, "emit event_context v1 and visibility_ray_evidence v1 payloads")
	outDir := fs.String("out-dir", "", "optional directory to write immutable raw batches compatible with cmd/replay and cmd/analyse")
	verifyReplay := fs.Bool("verify-replay", true, "verify written raw batches round-trip through internal/replay when -out-dir is set")
	listScenarios := fs.Bool("list-scenarios", false, "print available synthetic scenarios as JSON and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *listScenarios {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(simulator.Scenarios())
	}

	cfg := simulator.Config{
		Seed:                *seed,
		ServerID:            *serverID,
		MapID:               *mapID,
		Scenario:            *scenario,
		SessionsPerPlayer:   *sessions,
		TrialsPerSession:    *trials,
		IncludeEventContext: *includeContext,
	}
	res, err := simulator.Run(cfg)
	if err != nil {
		return fmt.Errorf("run synthetic simulation: %w", err)
	}

	summary := cliSummary{
		SimulatorVersion: res.SimulatorVersion,
		Config:           res.Config,
		DataQuality:      res.DataQuality,
		AlgorithmRunID:   res.AlgorithmRun.RunID,
		Candidates:       res.Candidates,
	}

	if *outDir != "" {
		written, err := simulator.WriteRawBatches(*outDir, res.Batches)
		if err != nil {
			return fmt.Errorf("write raw batches: %w", err)
		}
		summary.RawOutputDir = *outDir
		summary.BatchesWritten = written

		if *verifyReplay {
			stats, err := replay.Run(context.Background(), *outDir, replay.SinkFunc(func(_ context.Context, _ schema.Batch) error {
				return nil
			}))
			if err != nil {
				return fmt.Errorf("verify replay: %w", err)
			}
			if stats.Events != res.DataQuality.EventCount {
				return fmt.Errorf("replay verification event count mismatch: got %d, want %d", stats.Events, res.DataQuality.EventCount)
			}
			summary.ReplayVerified = true
		}
	}

	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(summary)
}
