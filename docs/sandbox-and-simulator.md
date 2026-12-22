# Synthetic Telemetry Replay Simulator & Case-Review Sandbox

The repository includes a deterministic synthetic telemetry replay simulator (`cmd/simulate` and `internal/simulator`) and a zero-dependency interactive case-review UI sandbox (`cmd/sandboxd` and `internal/sandboxweb`) for evaluating the full analysis and human-review workflow without PostgreSQL, Steam login, a live DayZ server, or real player data.

## Privacy and safety guarantees

- **Strictly synthetic data:** every player ID (`synth_*`), session ID (`synth-run-*`), server ID, coordinate, visibility ray, and audio cue is generated deterministically from a numeric seed. Zero real player PII, Steam IDs, or IP addresses are ever used.
- **Real analysis pipeline:** generated batches pass `pkg/schema.Batch.Validate()` and run through the production `internal/observations`, `internal/cues`, `internal/features`, and `internal/ranking` packages without shortcuts.
- **Non-verdict policy preserved:** the sandbox reproduces the same conservative breadth gates, audio-cue suppression, matched conditional logistic regression, leave-one-session-out stability, and fail-closed negative controls as production.

## Scenarios

| Scenario | Purpose |
|---|---|
| `mixed-cohort` | Four synthetic players covering unexplained elevated readiness (`REVIEW`), audio-explained combatant (`KNOWN`/`PLAUSIBLE` gunshots and footsteps), normal 1PP baseline (`MONITOR`), and sparse activity (`INSUFFICIENT_DATA`). |
| `elevated-unexplained` | Multi-session unexplained hidden-awareness outlier paired with a baseline control peer. |
| `audio-explained` | Active combatant whose concealed reactions follow nearby server-derived gunshots and sprinting footsteps. |
| `baseline-null` | Legitimate 1PP survivors with matched hidden and neutral readiness rates (~15–20%). |
| `insufficient-breadth` | Low-volume activity below the 20-trial / 3-session / 5-target breadth gates. |

## CLI synthetic replay simulator (`cmd/simulate`)

Generate synthetic telemetry batches, persist them as immutable raw JSON files via `internal/storage.RawStore`, verify deterministic replay via `internal/replay`, and print the full analysis summary:

```bash
go run ./cmd/simulate -scenario mixed-cohort -seed 42 -out-dir ./tmp/synth-raw
```

Those raw files are directly compatible with the existing offline tools:

```bash
go run ./cmd/replay -raw-dir ./tmp/synth-raw -validate-only
go run ./cmd/analyse -raw-dir ./tmp/synth-raw
```

## Interactive case-review UI sandbox (`cmd/sandboxd`)

Start the local loopback workbench (defaults to `http://127.0.0.1:8084`):

```bash
go run ./cmd/sandboxd
```

Or inspect an existing immutable raw-batch directory interactively:

```bash
go run ./cmd/sandboxd -raw-dir ./tmp/synth-raw
```

### Workbench capabilities

- **Live replay controls:** switch scenarios, seeds, session counts, and trial counts via `POST /api/sandbox/replay`, or export the synthetic batches JSON.
- **Ranked case-review queue:** filter by review tier (`REVIEW`, `MONITOR`, `INSUFFICIENT_DATA`) and inspect transparent gate reasons and KPI metrics (readiness lift & 95% LB, matched conditional-logit odds ratio, LOSO session stability, concealed-sector circular permutation, experimental pre-exposure intervals).
- **2D tactical & 5-point visibility-ray replay canvas:** inspect `event_context` v1 observer/target state and `visibility_ray_evidence` v1 (`HEAD`, `TORSO`, `PELVIS`, `LEFT_UPPER`, `RIGHT_UPPER` contacts and blocker object types), toggle between final and `occlusion_start` probes on sustained `ROBUSTLY_OCCLUDED` incidents, view audio cue audibility rings, and scrub or animate event frames.
- **Human review dispositions & audit trail:** submit review decisions through the standard `POST /v1/review-cases/{id}/dispositions` API and inspect live case status updates.
- **Session timeline explorer:** browse full Tier A / B / C event streams via `/v1/explore/sessions` and `/v1/explore/timeline`.
