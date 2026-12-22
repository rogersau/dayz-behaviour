package simulator

import (
	"context"
	"strings"
	"testing"

	"github.com/rogersau/dayz-behaviour/internal/ranking"
	"github.com/rogersau/dayz-behaviour/internal/replay"
	"github.com/rogersau/dayz-behaviour/pkg/schema"
)

func TestRunMixedCohortDeterminismAndArchetypes(t *testing.T) {
	cfg := DefaultConfig()
	first, err := Run(cfg)
	if err != nil {
		t.Fatalf("first run failed: %v", err)
	}
	second, err := Run(cfg)
	if err != nil {
		t.Fatalf("second run failed: %v", err)
	}
	if first.AlgorithmRun.RunID != second.AlgorithmRun.RunID {
		t.Fatalf("expected deterministic run ID, got %s vs %s", first.AlgorithmRun.RunID, second.AlgorithmRun.RunID)
	}
	if len(first.Candidates) != 4 {
		t.Fatalf("expected 4 synthetic candidates in mixed-cohort, got %d", len(first.Candidates))
	}
	if first.DataQuality.StrongHiddenObservationCount == 0 || first.DataQuality.NeutralControlObservationCount == 0 {
		t.Fatalf("expected both hidden and neutral observations: %+v", first.DataQuality)
	}
	if first.DataQuality.GunshotCueCount == 0 && first.DataQuality.FootstepCueCount == 0 {
		t.Fatalf("expected server-derived audio cues to be enriched: %+v", first.DataQuality)
	}

	byPlayer := map[string]CandidateAnalysis{}
	for _, cand := range first.Candidates {
		if !strings.HasPrefix(cand.PlayerID, "synth_") {
			t.Fatalf("expected strictly synthetic player ID, got %q", cand.PlayerID)
		}
		byPlayer[cand.PlayerID] = cand
	}

	alpha := byPlayer["synth_alpha_hidden"]
	if alpha.ReviewPriority.Tier != ranking.Review {
		t.Fatalf("alpha tier = %s (reasons=%v), want REVIEW (high-priority conservatively gated by unavailable trajectory negative controls)", alpha.ReviewPriority.Tier, alpha.ReviewPriority.Reasons)
	}
	if alpha.Readiness.ReadinessLiftLowerBound < 0.15 {
		t.Fatalf("alpha readiness lift lower bound = %.3f, want >= 0.15", alpha.Readiness.ReadinessLiftLowerBound)
	}
	if !alpha.MatchedModel.Converged || alpha.MatchedModel.Separated || alpha.MatchedModel.Lower95 <= 1 {
		t.Fatalf("alpha matched model did not converge cleanly: %+v", alpha.MatchedModel)
	}
	if !alpha.Stability.DirectionStable {
		t.Fatalf("alpha LOSO stability expected direction-stable: %+v", alpha.Stability)
	}
	if alpha.SectorSelection.SampleCount == 0 {
		t.Fatalf("alpha sector selection expected samples")
	}

	bravo := byPlayer["synth_bravo_audio"]
	if bravo.AudioCueCount == 0 {
		t.Fatalf("bravo expected audio cue facts, got 0")
	}
	if bravo.ReviewPriority.Tier == ranking.Review || bravo.ReviewPriority.Tier == ranking.HighPriority {
		t.Fatalf("bravo should be suppressed by audio cues, got tier %s", bravo.ReviewPriority.Tier)
	}

	charlie := byPlayer["synth_charlie_baseline"]
	if charlie.ReviewPriority.Tier != ranking.Monitor {
		t.Fatalf("charlie baseline tier = %s, want MONITOR", charlie.ReviewPriority.Tier)
	}

	delta := byPlayer["synth_delta_sparse"]
	if delta.ReviewPriority.Tier != ranking.InsufficientData {
		t.Fatalf("delta sparse tier = %s, want INSUFFICIENT_DATA", delta.ReviewPriority.Tier)
	}
}

func TestWriteRawBatchesAndReplayRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Scenario = ScenarioElevatedUnexplained
	cfg.Seed = 101
	res, err := Run(cfg)
	if err != nil {
		t.Fatalf("run simulator: %v", err)
	}

	rawDir := t.TempDir()
	written, err := WriteRawBatches(rawDir, res.Batches)
	if err != nil {
		t.Fatalf("write raw batches: %v", err)
	}
	if written != len(res.Batches) {
		t.Fatalf("written = %d, want %d", written, len(res.Batches))
	}

	var replayed []schema.Batch
	stats, err := replay.Run(context.Background(), rawDir, replay.SinkFunc(func(_ context.Context, batch schema.Batch) error {
		replayed = append(replayed, batch)
		return nil
	}))
	if err != nil {
		t.Fatalf("replay raw batches: %v", err)
	}
	if stats.Batches != written || stats.Events != res.DataQuality.EventCount {
		t.Fatalf("replay stats = %+v, want batches=%d events=%d", stats, written, res.DataQuality.EventCount)
	}

	reanalyzed, err := AnalyzeBatches(replayed, cfg)
	if err != nil {
		t.Fatalf("re-analyze replayed batches: %v", err)
	}
	if len(reanalyzed.Candidates) != len(res.Candidates) {
		t.Fatalf("reanalyzed candidates = %d, want %d", len(reanalyzed.Candidates), len(res.Candidates))
	}
}

func TestIncidentsContainEventContextV1AndRayEvidence(t *testing.T) {
	cfg := DefaultConfig()
	cfg.IncludeEventContext = true
	res, err := Run(cfg)
	if err != nil {
		t.Fatalf("run simulator: %v", err)
	}

	foundHiddenWithRays := false
	foundNeutralWithoutTarget := false
	for _, inc := range res.Incidents {
		if inc.Summary.StrongHidden {
			if inc.EventContext == nil || inc.EventContext.Version != "v1" || inc.EventContext.Target == nil {
				t.Fatalf("hidden incident %s missing event_context v1 with target", inc.Summary.IncidentID)
			}
			if inc.RayEvidence == nil || inc.RayEvidence.Version != "v1" || len(inc.RayEvidence.Points) != 5 {
				t.Fatalf("hidden incident %s missing 5-point visibility_ray_evidence v1", inc.Summary.IncidentID)
			}
			if inc.OcclusionStartEventContext == nil || inc.OcclusionStartRayEvidence == nil {
				t.Fatalf("hidden incident %s missing occlusion-start sustained evidence", inc.Summary.IncidentID)
			}
			foundHiddenWithRays = true
		}
		if inc.Summary.ControlEligible {
			if inc.EventContext == nil || inc.EventContext.Version != "v1" || inc.EventContext.Target != nil {
				t.Fatalf("neutral incident %s must omit target in event_context v1", inc.Summary.IncidentID)
			}
			foundNeutralWithoutTarget = true
		}
	}
	if !foundHiddenWithRays || !foundNeutralWithoutTarget {
		t.Fatalf("expected both hidden ray evidence (%v) and neutral omission (%v)", foundHiddenWithRays, foundNeutralWithoutTarget)
	}
}

func TestAllScenariosProduceValidResults(t *testing.T) {
	for _, sc := range Scenarios() {
		cfg := DefaultConfig()
		cfg.Scenario = sc.ID
		res, err := Run(cfg)
		if err != nil {
			t.Fatalf("scenario %s failed: %v", sc.ID, err)
		}
		if len(res.Batches) == 0 || len(res.Candidates) == 0 {
			t.Fatalf("scenario %s produced empty output", sc.ID)
		}
	}
	if _, err := Run(Config{Scenario: "invalid-scenario"}); err == nil {
		t.Fatal("expected error for invalid scenario")
	}
}
