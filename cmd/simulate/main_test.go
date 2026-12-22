package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestSimulateCLIWritesAndVerifiesRawBatches(t *testing.T) {
	rawDir := t.TempDir()
	var buf bytes.Buffer
	if err := run([]string{"-scenario", "mixed-cohort", "-seed", "42", "-out-dir", rawDir, "-verify-replay=true"}, &buf); err != nil {
		t.Fatalf("simulate CLI failed: %v", err)
	}
	var parsed cliSummary
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("decode CLI summary: %v", err)
	}
	if parsed.BatchesWritten == 0 || !parsed.ReplayVerified {
		t.Fatalf("expected verified written batches, got %+v", parsed)
	}
	if len(parsed.Candidates) != 4 {
		t.Fatalf("expected 4 candidates, got %d", len(parsed.Candidates))
	}
}

func TestSimulateCLIListScenarios(t *testing.T) {
	var buf bytes.Buffer
	if err := run([]string{"-list-scenarios"}, &buf); err != nil {
		t.Fatalf("list scenarios failed: %v", err)
	}
	if !bytes.Contains(buf.Bytes(), []byte("mixed-cohort")) {
		t.Fatalf("expected mixed-cohort in scenario list: %s", buf.String())
	}
}
