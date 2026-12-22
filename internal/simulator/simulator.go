package simulator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"

	"github.com/rogersau/dayz-behaviour/internal/cues"
	"github.com/rogersau/dayz-behaviour/internal/explorer"
	"github.com/rogersau/dayz-behaviour/internal/features"
	"github.com/rogersau/dayz-behaviour/internal/observations"
	"github.com/rogersau/dayz-behaviour/internal/ranking"
	"github.com/rogersau/dayz-behaviour/internal/review"
	"github.com/rogersau/dayz-behaviour/internal/storage"
	"github.com/rogersau/dayz-behaviour/pkg/schema"
)

const (
	Version                     = "synthetic-replay-v1"
	ScenarioMixedCohort         = "mixed-cohort"
	ScenarioElevatedUnexplained = "elevated-unexplained"
	ScenarioAudioExplained      = "audio-explained"
	ScenarioBaselineNull        = "baseline-null"
	ScenarioInsufficientBreadth = "insufficient-breadth"

	defaultServerID         = "synth-dayz-1pp-sandbox"
	defaultMapID            = "chernarusplus"
	defaultVisibilityValID  = "synth-fixture-1pp-v1"
	defaultSamplingPolicy   = "dual-stream-v2-neutral-controls"
	defaultVisibilityPolicy = "validated-first-person-head-v1"
	defaultCollectorVersion = "synthetic-replay-v1"
)

type ScenarioInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

func Scenarios() []ScenarioInfo {
	return []ScenarioInfo{
		{
			ID:          ScenarioMixedCohort,
			Label:       "Mixed Cohort (4 archetypes)",
			Description: "Four synthetic players demonstrating unexplained hidden-awareness lift, audio-explained combat, normal baseline play, and insufficient breadth gating.",
		},
		{
			ID:          ScenarioElevatedUnexplained,
			Label:       "Elevated Unexplained Readiness",
			Description: "Multi-session synthetic player with high unexplained hidden-target readiness lift, converged matched model, stable LOSO direction, and concealed-sector turns.",
		},
		{
			ID:          ScenarioAudioExplained,
			Label:       "Audio-Explained Combatant",
			Description: "Synthetic player reacting promptly to concealed targets after nearby server-derived gunshots and sprinting footsteps that classify as KNOWN/PLAUSIBLE cues.",
		},
		{
			ID:          ScenarioBaselineNull,
			Label:       "Normal 1PP Baseline",
			Description: "Two typical synthetic players clearing breadth gates with matched hidden and neutral readiness rates (~20%), landing in MONITOR.",
		},
		{
			ID:          ScenarioInsufficientBreadth,
			Label:       "Insufficient Breadth / Sparse",
			Description: "Sparse synthetic activity below the 20-trial / 3-session / 5-target gates demonstrating fail-closed INSUFFICIENT_DATA handling.",
		},
	}
}

type Config struct {
	Seed                int64  `json:"seed"`
	ServerID            string `json:"server_id"`
	MapID               string `json:"map_id"`
	Scenario            string `json:"scenario"`
	SessionsPerPlayer   int    `json:"sessions_per_player"`
	TrialsPerSession    int    `json:"trials_per_session"`
	IncludeEventContext bool   `json:"include_event_context"`
}

func DefaultConfig() Config {
	return Config{
		Seed:                42,
		ServerID:            defaultServerID,
		MapID:               defaultMapID,
		Scenario:            ScenarioMixedCohort,
		SessionsPerPlayer:   4,
		TrialsPerSession:    10,
		IncludeEventContext: true,
	}
}

func (c Config) Normalized() (Config, error) {
	if c.Seed == 0 {
		c.Seed = 42
	}
	c.ServerID = strings.TrimSpace(c.ServerID)
	if c.ServerID == "" {
		c.ServerID = defaultServerID
	}
	c.MapID = strings.ToLower(strings.TrimSpace(c.MapID))
	if c.MapID == "" {
		c.MapID = defaultMapID
	}
	c.Scenario = strings.TrimSpace(c.Scenario)
	if c.Scenario == "" {
		c.Scenario = ScenarioMixedCohort
	}
	switch c.Scenario {
	case ScenarioMixedCohort, ScenarioElevatedUnexplained, ScenarioAudioExplained, ScenarioBaselineNull, ScenarioInsufficientBreadth:
	default:
		return Config{}, fmt.Errorf("unknown scenario %q", c.Scenario)
	}
	if c.SessionsPerPlayer <= 0 {
		c.SessionsPerPlayer = 4
	}
	if c.SessionsPerPlayer > 10 {
		c.SessionsPerPlayer = 10
	}
	if c.TrialsPerSession <= 0 {
		c.TrialsPerSession = 10
	}
	if c.TrialsPerSession > 30 {
		c.TrialsPerSession = 30
	}
	return c, nil
}

type DataQuality struct {
	BatchCount                       int      `json:"batch_count"`
	EventCount                       int      `json:"event_count"`
	ObservationCount                 int      `json:"observation_count"`
	StrongHiddenObservationCount     int      `json:"strong_hidden_observation_count"`
	NeutralControlObservationCount   int      `json:"neutral_control_observation_count"`
	VisiblePositiveControlCount      int      `json:"visible_positive_control_observation_count"`
	DroppedRandomOpportunityCount    int      `json:"dropped_random_opportunity_count"`
	AudioExplanatoryObservationCount int      `json:"audio_explanatory_observation_count"`
	GunshotCueCount                  int      `json:"gunshot_cue_count"`
	FootstepCueCount                 int      `json:"footstep_cue_count"`
	Limitations                      []string `json:"limitations"`
}

type CandidateAnalysis struct {
	CandidateID      string                          `json:"candidate_id"`
	CaseID           string                          `json:"case_id"`
	PlayerID         string                          `json:"player_id"`
	Archetype        string                          `json:"archetype"`
	ArchetypeSummary string                          `json:"archetype_summary"`
	PlayerSessions   []string                        `json:"player_sessions"`
	Readiness        features.ReadinessResult        `json:"readiness"`
	MatchedModel     features.ConditionalLogitResult `json:"matched_model"`
	Stability        features.StabilityResult        `json:"stability"`
	NegativeControls features.NegativeControlResult  `json:"negative_controls"`
	SectorSelection  features.SectorResult           `json:"sector_selection"`
	PreExposure      features.PreExposureResult      `json:"pre_exposure"`
	ReviewPriority   ranking.Decision                `json:"review_priority"`
	ReviewCandidate  review.Candidate                `json:"review_candidate"`
	IncidentCount    int                             `json:"incident_count"`
	AudioCueCount    int                             `json:"audio_cue_count"`
}

type SpatialPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

type RayPointEvidence struct {
	PointName             string       `json:"point_name"`
	RayOrigin             SpatialPoint `json:"ray_origin"`
	RayDestination        SpatialPoint `json:"ray_destination"`
	Result                string       `json:"result"`
	ContactPresent        bool         `json:"contact_present"`
	ContactPosition       SpatialPoint `json:"contact_position"`
	ContactDirection      SpatialPoint `json:"contact_direction"`
	ContactDistanceMetres float64      `json:"contact_distance_metres"`
	ContactComponent      int          `json:"contact_component"`
	ContactHierarchyLevel int          `json:"contact_hierarchy_level"`
	ContactObjectType     string       `json:"contact_object_type"`
	BlockerType           string       `json:"blocker_type"`
}

type RayEvidenceSet struct {
	Version string             `json:"version"`
	Points  []RayPointEvidence `json:"points"`
}

type ActorContext struct {
	PlayerID        string       `json:"player_id"`
	PlayerSessionID string       `json:"player_session_id"`
	Position        SpatialPoint `json:"position"`
	Velocity        SpatialPoint `json:"velocity"`
	Orientation     SpatialPoint `json:"orientation"`
	MovementHeading SpatialPoint `json:"movement_heading"`
	MovementSpeed   float64      `json:"movement_speed_mps"`
	StanceID        int          `json:"stance_id"`
	MovementState   string       `json:"movement_state"`
	Alive           bool         `json:"alive"`
	Unconscious     bool         `json:"unconscious"`
	WeaponRaised    bool         `json:"weapon_raised"`
	ItemInHands     string       `json:"item_in_hands_type_id"`
}

type EventContextSnapshot struct {
	Version    string        `json:"version"`
	CapturedMS int64         `json:"captured_ms"`
	Observer   ActorContext  `json:"observer"`
	Target     *ActorContext `json:"target,omitempty"`
}

type AudioOverlay struct {
	CueType       string       `json:"cue_type"`
	Audibility    string       `json:"audibility"`
	OccurredMS    int64        `json:"occurred_ms"`
	SourcePos     SpatialPoint `json:"source_position"`
	DistanceM     float64      `json:"distance_metres"`
	LikelyRangeM  float64      `json:"likely_range_metres"`
	MaximumRangeM float64      `json:"maximum_range_metres"`
	Summary       string       `json:"summary"`
}

type ReplayFrame struct {
	TimeMS           int64         `json:"time_ms"`
	Label            string        `json:"label"`
	EventType        string        `json:"event_type"`
	Authority        string        `json:"authority"`
	ObserverPosition SpatialPoint  `json:"observer_position"`
	ObserverYawDeg   float64       `json:"observer_yaw_deg"`
	WeaponRaised     bool          `json:"weapon_raised"`
	TargetPosition   *SpatialPoint `json:"target_position,omitempty"`
}

type IncidentSummary struct {
	IncidentID          string   `json:"incident_id"`
	CandidateID         string   `json:"candidate_id"`
	PlayerID            string   `json:"player_id"`
	PlayerSessionID     string   `json:"player_session_id"`
	TargetPlayerID      string   `json:"target_player_id,omitempty"`
	StartedMS           int64    `json:"started_ms"`
	VisibilityClass     string   `json:"visibility_class"`
	CueClass            string   `json:"cue_class"`
	OutcomeObserved     bool     `json:"outcome_observed"`
	StrongHidden        bool     `json:"strong_hidden_eligible"`
	ControlEligible     bool     `json:"control_eligible"`
	OcclusionDurationMS int64    `json:"occlusion_duration_ms"`
	DistanceBand        string   `json:"distance_band"`
	AreaCell            string   `json:"area_cell"`
	BlockerType         string   `json:"blocker_type,omitempty"`
	CueTypes            []string `json:"cue_types,omitempty"`
}

type IncidentDetail struct {
	Summary                    IncidentSummary          `json:"summary"`
	Observation                observations.Observation `json:"observation"`
	ReviewIncident             review.Incident          `json:"review_incident"`
	EventContext               *EventContextSnapshot    `json:"event_context,omitempty"`
	OcclusionStartEventContext *EventContextSnapshot    `json:"occlusion_start_event_context,omitempty"`
	RayEvidence                *RayEvidenceSet          `json:"visibility_ray_evidence,omitempty"`
	OcclusionStartRayEvidence  *RayEvidenceSet          `json:"occlusion_start_ray_evidence,omitempty"`
	AudioOverlays              []AudioOverlay           `json:"audio_overlays,omitempty"`
	ReplayFrames               []ReplayFrame            `json:"replay_frames,omitempty"`
}

type Result struct {
	Config           Config                         `json:"config"`
	SimulatorVersion string                         `json:"simulator_version"`
	GeneratedAt      time.Time                      `json:"generated_at"`
	Batches          []schema.Batch                 `json:"-"`
	Observations     []observations.Observation     `json:"-"`
	MatchedStrata    []features.MatchedStratum      `json:"-"`
	NegativeControls features.NegativeControlResult `json:"negative_controls"`
	Candidates       []CandidateAnalysis            `json:"candidates"`
	Incidents        []IncidentDetail               `json:"-"`
	IncidentIndex    map[string]IncidentDetail      `json:"-"`
	DataQuality      DataQuality                    `json:"data_quality"`
	AlgorithmRun     review.AlgorithmRun            `json:"algorithm_run"`
	Explorer         *explorer.MemoryRepository     `json:"-"`
	Review           *review.MemoryRepository       `json:"-"`
}

type playerArchetype struct {
	PlayerID           string
	Archetype          string
	Summary            string
	Sessions           int
	HiddenTrialsPerSes int
	NeutralPerSes      int
	VisiblePerSes      int
	HiddenReadinessP   float64
	NeutralReadinessP  float64
	AudioCueRate       float64
	SectorTurnAlign    bool
	PreExposureRate    float64
	WeaponType         string
	AreaAnchor         [2]float64
}

func Run(cfg Config) (*Result, error) {
	normalized, err := cfg.Normalized()
	if err != nil {
		return nil, err
	}
	rng := rand.New(rand.NewSource(normalized.Seed))
	profiles := scenarioProfiles(normalized)
	archetypeByPlayer := make(map[string]playerArchetype, len(profiles))
	for _, profile := range profiles {
		archetypeByPlayer[profile.PlayerID] = profile
	}

	batches, err := generateBatches(normalized, profiles, rng)
	if err != nil {
		return nil, err
	}
	for index, batch := range batches {
		if err := batch.Validate(); err != nil {
			return nil, fmt.Errorf("generated batch %d invalid: %w", index, err)
		}
	}
	return analyzeBatches(batches, normalized, archetypeByPlayer)
}

func AnalyzeBatches(batches []schema.Batch, cfg Config) (*Result, error) {
	normalized, err := cfg.Normalized()
	if err != nil {
		return nil, err
	}
	for index, batch := range batches {
		if err := batch.Validate(); err != nil {
			return nil, fmt.Errorf("batch %d invalid: %w", index, err)
		}
	}
	return analyzeBatches(batches, normalized, nil)
}

func WriteRawBatches(root string, batches []schema.Batch) (int, error) {
	store, err := storage.NewRawStore(root)
	if err != nil {
		return 0, err
	}
	written := 0
	for _, batch := range batches {
		if err := batch.Validate(); err != nil {
			return written, err
		}
		if err := store.Put(batch); err != nil {
			if errors.Is(err, storage.ErrAlreadyStored) {
				continue
			}
			return written, err
		}
		written++
	}
	return written, nil
}

func scenarioProfiles(cfg Config) []playerArchetype {
	hiddenPerSes := cfg.TrialsPerSession
	neutralPerSes := cfg.TrialsPerSession
	if neutralPerSes < 6 {
		neutralPerSes = 6
	}
	switch cfg.Scenario {
	case ScenarioElevatedUnexplained:
		return []playerArchetype{
			{
				PlayerID: "synth_alpha_hidden", Archetype: "elevated_unexplained",
				Summary:  "Synthetic high-readiness hidden-target outlier with converged matched odds ratio, LOSO stability, and aligned concealed-sector turns.",
				Sessions: maxInt(cfg.SessionsPerPlayer, 4), HiddenTrialsPerSes: maxInt(hiddenPerSes, 8), NeutralPerSes: maxInt(neutralPerSes, 8), VisiblePerSes: 2,
				HiddenReadinessP: 0.84, NeutralReadinessP: 0.14, AudioCueRate: 0.08, SectorTurnAlign: true, PreExposureRate: 0.65,
				WeaponType: "M4A1", AreaAnchor: [2]float64{4550, 10250},
			},
			{
				PlayerID: "synth_control_peer", Archetype: "baseline_normal",
				Summary:  "Synthetic control peer operating in matching areas with balanced hidden and neutral readiness rates.",
				Sessions: maxInt(cfg.SessionsPerPlayer, 4), HiddenTrialsPerSes: maxInt(hiddenPerSes, 6), NeutralPerSes: maxInt(neutralPerSes, 6), VisiblePerSes: 2,
				HiddenReadinessP: 0.22, NeutralReadinessP: 0.20, AudioCueRate: 0.25, SectorTurnAlign: false, PreExposureRate: 0.10,
				WeaponType: "AK74", AreaAnchor: [2]float64{4650, 10250},
			},
		}
	case ScenarioAudioExplained:
		return []playerArchetype{
			{
				PlayerID: "synth_bravo_audio", Archetype: "audio_explained",
				Summary:  "Synthetic active combatant whose hidden-target weapon raises follow nearby unsuppressed gunshots and sprinting footsteps classified by the audio cue ledger.",
				Sessions: maxInt(cfg.SessionsPerPlayer, 4), HiddenTrialsPerSes: maxInt(hiddenPerSes, 9), NeutralPerSes: maxInt(neutralPerSes, 8), VisiblePerSes: 2,
				HiddenReadinessP: 0.86, NeutralReadinessP: 0.18, AudioCueRate: 0.82, SectorTurnAlign: false, PreExposureRate: 0.25,
				WeaponType: "KA101", AreaAnchor: [2]float64{6150, 7750},
			},
		}
	case ScenarioBaselineNull:
		return []playerArchetype{
			{
				PlayerID: "synth_charlie_baseline", Archetype: "baseline_normal",
				Summary:  "Synthetic legitimate 1PP survivor passing breadth gates with near-zero readiness lift between concealed and neutral opportunities.",
				Sessions: maxInt(cfg.SessionsPerPlayer, 4), HiddenTrialsPerSes: maxInt(hiddenPerSes, 7), NeutralPerSes: maxInt(neutralPerSes, 7), VisiblePerSes: 2,
				HiddenReadinessP: 0.20, NeutralReadinessP: 0.19, AudioCueRate: 0.20, SectorTurnAlign: false, PreExposureRate: 0.15,
				WeaponType: "M16A2", AreaAnchor: [2]float64{7250, 6450},
			},
			{
				PlayerID: "synth_echo_baseline", Archetype: "baseline_normal",
				Summary:  "Synthetic cautious survivor with low overall readiness in both concealed and neutral controls.",
				Sessions: maxInt(cfg.SessionsPerPlayer, 4), HiddenTrialsPerSes: maxInt(hiddenPerSes, 7), NeutralPerSes: maxInt(neutralPerSes, 7), VisiblePerSes: 2,
				HiddenReadinessP: 0.14, NeutralReadinessP: 0.16, AudioCueRate: 0.15, SectorTurnAlign: false, PreExposureRate: 0.10,
				WeaponType: "SKS", AreaAnchor: [2]float64{7350, 6550},
			},
		}
	case ScenarioInsufficientBreadth:
		return []playerArchetype{
			{
				PlayerID: "synth_delta_sparse", Archetype: "insufficient_breadth",
				Summary:  "Synthetic short-session player below the 20-trial / 3-session / 5-target breadth thresholds; held at INSUFFICIENT_DATA despite elevated raw rate.",
				Sessions: 2, HiddenTrialsPerSes: 5, NeutralPerSes: 5, VisiblePerSes: 1,
				HiddenReadinessP: 0.80, NeutralReadinessP: 0.10, AudioCueRate: 0.0, SectorTurnAlign: false, PreExposureRate: 0.20,
				WeaponType: "Mosin9130", AreaAnchor: [2]float64{3850, 8950},
			},
		}
	default: // ScenarioMixedCohort
		return []playerArchetype{
			{
				PlayerID: "synth_alpha_hidden", Archetype: "elevated_unexplained",
				Summary:  "Synthetic unexplained hidden-awareness outlier: repeated combat readiness on robustly occluded targets without captured visual/audio cues, passing breadth, matched odds-ratio, and LOSO stability gates.",
				Sessions: maxInt(cfg.SessionsPerPlayer, 4), HiddenTrialsPerSes: maxInt(hiddenPerSes, 8), NeutralPerSes: maxInt(neutralPerSes, 8), VisiblePerSes: 2,
				HiddenReadinessP: 0.84, NeutralReadinessP: 0.14, AudioCueRate: 0.08, SectorTurnAlign: true, PreExposureRate: 0.65,
				WeaponType: "M4A1", AreaAnchor: [2]float64{4550, 10250},
			},
			{
				PlayerID: "synth_bravo_audio", Archetype: "audio_explained",
				Summary:  "Synthetic audio-explained combatant: reacts strongly while targets are concealed, but nearby server-derived gunshots and sprinting footsteps classify most incidents as KNOWN/PLAUSIBLE.",
				Sessions: maxInt(cfg.SessionsPerPlayer, 4), HiddenTrialsPerSes: maxInt(hiddenPerSes, 8), NeutralPerSes: maxInt(neutralPerSes, 8), VisiblePerSes: 2,
				HiddenReadinessP: 0.85, NeutralReadinessP: 0.18, AudioCueRate: 0.80, SectorTurnAlign: false, PreExposureRate: 0.25,
				WeaponType: "KA101", AreaAnchor: [2]float64{6150, 7750},
			},
			{
				PlayerID: "synth_charlie_baseline", Archetype: "baseline_normal",
				Summary:  "Synthetic baseline 1PP survivor: clears breadth gates across 4 sessions and 6+ targets with comparable hidden (~20%) and neutral (~19%) readiness rates.",
				Sessions: maxInt(cfg.SessionsPerPlayer, 4), HiddenTrialsPerSes: maxInt(hiddenPerSes, 7), NeutralPerSes: maxInt(neutralPerSes, 7), VisiblePerSes: 2,
				HiddenReadinessP: 0.21, NeutralReadinessP: 0.19, AudioCueRate: 0.20, SectorTurnAlign: false, PreExposureRate: 0.10,
				WeaponType: "M16A2", AreaAnchor: [2]float64{7250, 6450},
			},
			{
				PlayerID: "synth_delta_sparse", Archetype: "insufficient_breadth",
				Summary:  "Synthetic newcomer with only 2 sessions and ~10 hidden trials: demonstrates fail-closed INSUFFICIENT_DATA breadth gating.",
				Sessions: 2, HiddenTrialsPerSes: 5, NeutralPerSes: 5, VisiblePerSes: 1,
				HiddenReadinessP: 0.78, NeutralReadinessP: 0.12, AudioCueRate: 0.0, SectorTurnAlign: false, PreExposureRate: 0.15,
				WeaponType: "SKS", AreaAnchor: [2]float64{3850, 8950},
			},
		}
	}
}

var syntheticTargets = []string{
	"synth_target_01",
	"synth_target_02",
	"synth_target_03",
	"synth_target_04",
	"synth_target_05",
	"synth_target_06",
	"synth_target_07",
	"synth_target_08",
}

var syntheticBlockers = []string{
	"Land_Mil_Barracks3",
	"Land_House_1W01",
	"Land_Wall_IndCnc_4",
	"Land_Barn_Metal_Big",
	"Land_Shed_M3",
}

func generateBatches(cfg Config, profiles []playerArchetype, rng *rand.Rand) ([]schema.Batch, error) {
	maxSessions := 0
	for _, p := range profiles {
		if p.Sessions > maxSessions {
			maxSessions = p.Sessions
		}
	}

	var batches []schema.Batch
	// Use deterministic synthetic base timestamp (2026-06-01T12:00:00Z) offset per session.
	baseEpochMS := int64(1780315200000)

	for sessionIdx := 0; sessionIdx < maxSessions; sessionIdx++ {
		serverSessionID := fmt.Sprintf("synth-run-%d-s%02d", cfg.Seed, sessionIdx+1)
		sessionBaseMS := baseEpochMS + int64(sessionIdx)*3_600_000
		var seq uint64
		var clientSeq uint64
		var events []schema.Event

		nextSeq := func() uint64 {
			seq++
			return seq
		}
		nextClientSeq := func() *uint64 {
			clientSeq++
			v := clientSeq
			return &v
		}
		addEvent := func(eventType string, source schema.EventSource, auth schema.SourceAuthority, timeMS int64, playerSessionID, playerID string, payload map[string]any) {
			raw, _ := json.Marshal(payload)
			ev := schema.Event{
				EventType:        eventType,
				Source:           source,
				SourceAuthority:  auth,
				SourceComponent:  "synthetic_simulator",
				SourceEventID:    fmt.Sprintf("%s:%d", serverSessionID, seq+1),
				CollectorVersion: defaultCollectorVersion,
				ServerSequence:   nextSeq(),
				ServerTimeMS:     timeMS,
				ServerReceiveMS:  timeMS + 12,
				PlayerSessionID:  playerSessionID,
				PlayerID:         playerID,
				Payload:          raw,
			}
			if source == schema.SourceClient {
				ev.ClientSequence = nextClientSeq()
				mono := timeMS - sessionBaseMS
				ev.ClientMonotonicTimeMS = &mono
			}
			events = append(events, ev)
		}

		for _, profile := range profiles {
			if sessionIdx >= profile.Sessions {
				continue
			}
			observerSessionID := serverSessionID + ":" + profile.PlayerID
			// Keep two stable area cells per session so each stratum has both hidden and neutral samples.
			cellAnchors := [][2]float64{
				{profile.AreaAnchor[0], profile.AreaAnchor[1]},
				{profile.AreaAnchor[0] + 100, profile.AreaAnchor[1]},
			}
			currentMS := sessionBaseMS + 30_000

			// Interleave hidden, neutral, and occasional visible opportunities so encounters & episodes separate cleanly.
			totalHidden := profile.HiddenTrialsPerSes
			totalNeutral := profile.NeutralPerSes
			totalSlots := totalHidden + totalNeutral + profile.VisiblePerSes
			slotKinds := make([]string, 0, totalSlots)
			for i := 0; i < totalHidden; i++ {
				slotKinds = append(slotKinds, "hidden")
			}
			for i := 0; i < totalNeutral; i++ {
				slotKinds = append(slotKinds, "neutral")
			}
			for i := 0; i < profile.VisiblePerSes; i++ {
				slotKinds = append(slotKinds, "visible")
			}
			// Deterministic interleave: hidden, neutral, hidden, neutral...
			rng.Shuffle(len(slotKinds), func(i, j int) { slotKinds[i], slotKinds[j] = slotKinds[j], slotKinds[i] })

			hiddenCount := 0
			for slotIdx, kind := range slotKinds {
				cell := cellAnchors[slotIdx%len(cellAnchors)]
				areaCell := fmt.Sprintf("%d:%d", int(math.Floor(cell[0]/100.0)), int(math.Floor(cell[1]/100.0)))
				obsX := round1(cell[0] + 15 + rng.Float64()*65)
				obsZ := round1(cell[1] + 15 + rng.Float64()*65)
				obsY := round1(310.0 + rng.Float64()*6.0)
				obsPos := []float64{obsX, obsY, obsZ}
				obsOrigin := []float64{obsX, round1(obsY + 1.62), obsZ}
				yawDeg := round1(rng.Float64() * 360.0)
				obsVel := velocityFromYaw(yawDeg, 1.35)

				// Baseline server PLAYER_SNAPSHOT 900ms before opportunity (needed by audio cue enrichment & map route).
				addEvent("PLAYER_SNAPSHOT", schema.SourceServer, schema.AuthorityServer, currentMS-900, observerSessionID, profile.PlayerID, map[string]any{
					"map_id":             cfg.MapID,
					"position":           obsPos,
					"velocity":           obsVel,
					"orientation":        []float64{yawDeg, 0, 0},
					"movement_speed_mps": 1.35,
					"stance_id":          0,
					"weapon_raised":      false,
					"item_in_hands":      profile.WeaponType,
					"area_cell":          areaCell,
				})

				switch kind {
				case "neutral":
					payload := map[string]any{
						"observer_player_id":             profile.PlayerID,
						"observer_player_session_id":     observerSessionID,
						"classification":                 "NO_RELEVANT_TARGET",
						"control_type":                   "NEUTRAL_NO_RELEVANT_TARGET",
						"observer_origin_mode":           "NOT_APPLICABLE",
						"observer_origin":                obsOrigin,
						"sampling_stream":                "random_opportunity",
						"sampling_policy_version":        defaultSamplingPolicy,
						"sampling_reason":                "prospective_no_target_trigger",
						"observer_eligible_count":        4,
						"observer_inclusion_probability": 0.5,
						"target_eligible_count":          0,
						"target_inclusion_probability":   1.0,
						"risk_set_definition":            "no_alive_nonself_within_radius",
						"risk_set_complete":              true,
						"queue_admission_probability":    1.0,
						"queue_delay_ms":                 int64(18 + rng.Intn(35)),
						"scheduler_load_state":           "normal",
						"visibility_policy_version":      "not_applicable",
						"probe_started_ms":               currentMS,
						"probe_completed_ms":             currentMS + 2,
						"map_id":                         cfg.MapID,
						"area_cell":                      areaCell,
						"observer_speed_mps":             1.35,
						"observer_stance_id":             0,
						"baseline_weapon_state":          "LOWERED",
						"camera_mode":                    "FIRST_PERSON_SERVER_POLICY",
						"server_population_count":        42,
					}
					if cfg.IncludeEventContext {
						payload["event_context"] = buildWireEventContext(currentMS, profile.PlayerID, observerSessionID, obsPos, obsVel, yawDeg, 1.35, 0, false, profile.WeaponType, nil)
					}
					addEvent("SAMPLING_OPPORTUNITY", schema.SourceServer, schema.AuthorityServer, currentMS, observerSessionID, profile.PlayerID, payload)

					if rng.Float64() < profile.NeutralReadinessP {
						decisionDelay := int64(750 + rng.Intn(2600))
						addEvent("DECISION_EDGE", schema.SourceClient, schema.AuthorityClient, currentMS+decisionDelay, observerSessionID, profile.PlayerID, map[string]any{
							"sampling_reason":           "WEAPON_RAISED",
							"event_time_lower_ms":       currentMS + decisionDelay - 90,
							"event_time_upper_ms":       currentMS + decisionDelay + 90,
							"event_time_estimate_ms":    currentMS + decisionDelay,
							"event_time_uncertainty_ms": 90,
							"event_timing_source":       "CLIENT_POLL_INTERVAL",
							"camera_position":           obsOrigin,
							"camera_direction":          unitVectorFromYaw(yawDeg),
						})
					}

				case "hidden":
					targetID := syntheticTargets[(sessionIdx*3+hiddenCount)%len(syntheticTargets)]
					if profile.Archetype == "insufficient_breadth" {
						targetID = syntheticTargets[hiddenCount%3]
					}
					hiddenCount++
					targetSessionID := serverSessionID + ":" + targetID

					bearingRad := rng.Float64() * 2 * math.Pi
					distanceM := round1(26.0 + rng.Float64()*58.0)
					targetX := round1(obsX + math.Sin(bearingRad)*distanceM)
					targetZ := round1(obsZ + math.Cos(bearingRad)*distanceM)
					targetY := round1(obsY + (rng.Float64()-0.5)*2.0)
					targetPos := []float64{targetX, targetY, targetZ}
					targetHead := []float64{targetX, round1(targetY + 1.62), targetZ}
					targetTorso := []float64{targetX, round1(targetY + 1.15), targetZ}
					targetYawDeg := round1(math.Mod(bearingRad*180/math.Pi+180, 360))
					targetSpeed := 1.4
					targetStance := "STAND"
					blocker := syntheticBlockers[(slotIdx+sessionIdx)%len(syntheticBlockers)]

					// Optional audio cue prior to hidden observation.
					if rng.Float64() < profile.AudioCueRate {
						if rng.Float64() < 0.55 {
							// Unsuppressed gunshot within 120m -> CAPTURED_STRONG_CUE -> KNOWN
							shotMS := currentMS - int64(1800+rng.Intn(4200))
							addEvent("PLAYER_SNAPSHOT", schema.SourceServer, schema.AuthorityServer, shotMS-400, observerSessionID, profile.PlayerID, map[string]any{
								"map_id": cfg.MapID, "position": obsPos, "velocity": obsVel, "orientation": []float64{yawDeg, 0, 0}, "area_cell": areaCell,
							})
							addEvent("SHOT_FIRED_SERVER", schema.SourceServer, schema.AuthorityServer, shotMS, targetSessionID, targetID, map[string]any{
								"source_player_id": targetID,
								"weapon_type":      "AKM",
								"ammo":             "Ammo_762x39",
								"is_suppressed":    false,
								"suppressor_type":  "",
								"position":         targetPos,
							})
						} else {
							// Nearby sprint footsteps on gravel within 15m -> LIKELY_AUDIO_CUE -> PLAUSIBLE
							closeDist := round1(9.0 + rng.Float64()*7.0)
							closeX := round1(obsX + math.Sin(bearingRad)*closeDist)
							closeZ := round1(obsZ + math.Cos(bearingRad)*closeDist)
							targetPos = []float64{closeX, targetY, closeZ}
							targetHead = []float64{closeX, round1(targetY + 1.62), closeZ}
							targetTorso = []float64{closeX, round1(targetY + 1.15), closeZ}
							distanceM = closeDist
							targetSpeed = 5.4
							stepMS := currentMS - int64(900+rng.Intn(1600))
							addEvent("PLAYER_SNAPSHOT", schema.SourceServer, schema.AuthorityServer, stepMS-300, observerSessionID, profile.PlayerID, map[string]any{
								"map_id": cfg.MapID, "position": obsPos, "velocity": obsVel, "orientation": []float64{yawDeg, 0, 0}, "area_cell": areaCell,
							})
							addEvent("MOVEMENT_AUDIO_OPPORTUNITY", schema.SourceServer, schema.AuthorityServer, stepMS, targetSessionID, targetID, map[string]any{
								"source_player_id":   targetID,
								"position":           targetPos,
								"movement_speed_mps": targetSpeed,
								"movement_state":     "SPRINT",
								"stance_name":        targetStance,
								"surface_type":       "gravel",
								"footwear_type":      "CombatBoots_Black",
							})
						}
					}

					occlusionDuration := int64(1100 + rng.Intn(550))
					firstProbeMS := currentMS - occlusionDuration
					firstObsPos := []float64{round1(obsX - obsVel[0]*1.2), obsY, round1(obsZ - obsVel[2]*1.2)}
					firstObsOrigin := []float64{firstObsPos[0], round1(obsY + 1.62), firstObsPos[2]}
					firstTargetPos := []float64{round1(targetPos[0] - 0.8), targetPos[1], round1(targetPos[2] - 0.6)}
					targetVel := velocityFromYaw(targetYawDeg, targetSpeed)

					payload := map[string]any{
						"observer_player_id":             profile.PlayerID,
						"target_player_id":               targetID,
						"observer_player_session_id":     observerSessionID,
						"target_player_session_id":       targetSessionID,
						"classification":                 "ROBUSTLY_OCCLUDED",
						"observer_origin_mode":           "VALIDATED_FIRST_PERSON_HEAD",
						"observer_origin":                obsOrigin,
						"target_head":                    targetHead,
						"target_torso":                   targetTorso,
						"blocker_type":                   blocker,
						"probe_count":                    5,
						"points_attempted":               5,
						"points_clear":                   0,
						"points_hard_blocked":            5,
						"points_ambiguous":               0,
						"head_point_result":              "HARD_BLOCKED",
						"torso_point_result":             "HARD_BLOCKED",
						"pelvis_point_result":            "HARD_BLOCKED",
						"left_upper_point_result":        "HARD_BLOCKED",
						"right_upper_point_result":       "HARD_BLOCKED",
						"bone_validity":                  true,
						"sampling_stream":                "random_opportunity",
						"sampling_policy_version":        defaultSamplingPolicy,
						"sampling_reason":                "prospective_random_pair",
						"observer_eligible_count":        4,
						"observer_inclusion_probability": 0.5,
						"target_eligible_count":          3,
						"target_inclusion_probability":   0.5,
						"risk_set_definition":            "alive_nonself_within_radius",
						"risk_set_complete":              true,
						"queue_admission_probability":    1.0,
						"queue_delay_ms":                 int64(22 + rng.Intn(40)),
						"scheduler_load_state":           "normal",
						"visibility_policy_version":      defaultVisibilityPolicy,
						"visibility_validation_id":       defaultVisibilityValID,
						"occlusion_duration_ms":          occlusionDuration,
						"probe_queued_ms":                currentMS - 25,
						"probe_started_ms":               currentMS,
						"probe_completed_ms":             currentMS + 3,
						"map_id":                         cfg.MapID,
						"area_cell":                      areaCell,
						"target_distance_metres":         distanceM,
						"observer_speed_mps":             1.35,
						"observer_stance_id":             0,
						"baseline_weapon_raised":         false,
						"baseline_weapon_state":          "LOWERED",
						"camera_mode":                    "FIRST_PERSON_SERVER_POLICY",
						"server_population_count":        42,
					}
					if cfg.IncludeEventContext {
						targetCtx := buildWirePlayerContext(targetID, targetSessionID, targetPos, targetVel, targetYawDeg, targetSpeed, 0, false, "AKM")
						payload["event_context"] = buildWireEventContext(currentMS, profile.PlayerID, observerSessionID, obsPos, obsVel, yawDeg, 1.35, 0, false, profile.WeaponType, targetCtx)
						payload["visibility_ray_evidence"] = buildWireRayEvidence(obsOrigin, targetPos, blocker, "HARD_BLOCKED")
						startTargetCtx := buildWirePlayerContext(targetID, targetSessionID, firstTargetPos, targetVel, targetYawDeg, targetSpeed, 0, false, "AKM")
						payload["occlusion_start_event_context"] = buildWireEventContext(firstProbeMS, profile.PlayerID, observerSessionID, firstObsPos, obsVel, yawDeg, 1.35, 0, false, profile.WeaponType, startTargetCtx)
						payload["occlusion_start_ray_evidence"] = buildWireRayEvidence(firstObsOrigin, firstTargetPos, blocker, "HARD_BLOCKED")
					}
					addEvent("VISIBILITY_OBSERVATION", schema.SourceServer, schema.AuthorityServer, currentMS, observerSessionID, profile.PlayerID, payload)

					// Readiness outcome inside the 5000ms decision window?
					if rng.Float64() < profile.HiddenReadinessP {
						decisionDelay := int64(650 + rng.Intn(2100))
						reason := "WEAPON_RAISED"
						if rng.Float64() < 0.35 {
							reason = "ADS_ENTERED"
						}
						targetBearingDeg := bearingDeg(obsPos, targetPos)
						camYaw := yawDeg
						if profile.SectorTurnAlign {
							camYaw = math.Mod(targetBearingDeg+(rng.Float64()-0.5)*14+360, 360)
						}
						addEvent("DECISION_EDGE", schema.SourceClient, schema.AuthorityClient, currentMS+decisionDelay, observerSessionID, profile.PlayerID, map[string]any{
							"sampling_reason":           reason,
							"event_time_lower_ms":       currentMS + decisionDelay - 85,
							"event_time_upper_ms":       currentMS + decisionDelay + 85,
							"event_time_estimate_ms":    currentMS + decisionDelay,
							"event_time_uncertainty_ms": 85,
							"event_timing_source":       "CLIENT_POLL_INTERVAL",
							"camera_position":           obsOrigin,
							"camera_direction":          unitVectorFromYaw(camYaw),
						})

						// Optional concealed-sector camera turn + event_enrichment probe.
						if profile.SectorTurnAlign || rng.Float64() < 0.35 {
							turnMS := currentMS + decisionDelay + 250
							turnYaw := rng.Float64() * 360.0
							if profile.SectorTurnAlign {
								turnYaw = math.Mod(targetBearingDeg+(rng.Float64()-0.5)*18+360, 360)
							}
							addEvent("DECISION_EDGE", schema.SourceClient, schema.AuthorityClient, turnMS, observerSessionID, profile.PlayerID, map[string]any{
								"sampling_reason":  "DELIBERATE_CAMERA_TURN",
								"camera_position":  obsOrigin,
								"camera_direction": unitVectorFromYaw(turnYaw),
							})
							enrichMS := turnMS + 320
							enrichPayload := map[string]any{
								"observer_player_id":             profile.PlayerID,
								"target_player_id":               targetID,
								"observer_player_session_id":     observerSessionID,
								"target_player_session_id":       targetSessionID,
								"classification":                 "ROBUSTLY_OCCLUDED",
								"observer_origin_mode":           "VALIDATED_FIRST_PERSON_HEAD",
								"observer_origin":                obsOrigin,
								"target_head":                    targetHead,
								"target_torso":                   targetTorso,
								"blocker_type":                   blocker,
								"sampling_stream":                "event_enrichment",
								"sampling_policy_version":        defaultSamplingPolicy,
								"sampling_reason":                "DELIBERATE_CAMERA_TURN",
								"observer_eligible_count":        4,
								"observer_inclusion_probability": 1.0,
								"target_eligible_count":          3,
								"target_inclusion_probability":   1.0,
								"risk_set_definition":            "alive_nonself_within_radius",
								"risk_set_complete":              true,
								"queue_admission_probability":    1.0,
								"queue_delay_ms":                 int64(15),
								"scheduler_load_state":           "normal",
								"visibility_policy_version":      defaultVisibilityPolicy,
								"visibility_validation_id":       defaultVisibilityValID,
								"occlusion_duration_ms":          occlusionDuration + 320,
								"probe_started_ms":               enrichMS,
								"probe_completed_ms":             enrichMS + 2,
								"map_id":                         cfg.MapID,
								"area_cell":                      areaCell,
							}
							addEvent("VISIBILITY_OBSERVATION", schema.SourceServer, schema.AuthorityServer, enrichMS, observerSessionID, profile.PlayerID, enrichPayload)
						}

						// Optional later exposure for experimental pre-exposure timing interval.
						if rng.Float64() < profile.PreExposureRate {
							exposureOffset := int64(1600 + rng.Intn(2200))
							exposureMS := currentMS + decisionDelay + exposureOffset
							exposedPos := []float64{round1(targetPos[0] + 3.2), targetPos[1], round1(targetPos[2] - 2.1)}
							exposedHead := []float64{exposedPos[0], round1(exposedPos[1] + 1.62), exposedPos[2]}
							exposedTorso := []float64{exposedPos[0], round1(exposedPos[1] + 1.15), exposedPos[2]}
							expPayload := map[string]any{
								"observer_player_id":             profile.PlayerID,
								"target_player_id":               targetID,
								"observer_player_session_id":     observerSessionID,
								"target_player_session_id":       targetSessionID,
								"classification":                 "EXPOSED",
								"observer_origin_mode":           "VALIDATED_FIRST_PERSON_HEAD",
								"observer_origin":                obsOrigin,
								"target_head":                    exposedHead,
								"target_torso":                   exposedTorso,
								"sampling_stream":                "event_enrichment",
								"sampling_policy_version":        defaultSamplingPolicy,
								"sampling_reason":                "POST_OCCLUSION_EXPOSURE",
								"observer_eligible_count":        4,
								"observer_inclusion_probability": 1.0,
								"target_eligible_count":          3,
								"target_inclusion_probability":   1.0,
								"risk_set_definition":            "alive_nonself_within_radius",
								"risk_set_complete":              true,
								"queue_admission_probability":    1.0,
								"queue_delay_ms":                 int64(14),
								"scheduler_load_state":           "normal",
								"visibility_policy_version":      defaultVisibilityPolicy,
								"visibility_validation_id":       defaultVisibilityValID,
								"probe_started_ms":               exposureMS,
								"probe_completed_ms":             exposureMS + 4,
								"map_id":                         cfg.MapID,
								"area_cell":                      areaCell,
							}
							if cfg.IncludeEventContext {
								expPayload["visibility_ray_evidence"] = buildWireRayEvidence(obsOrigin, exposedPos, "", "CLEAR")
							}
							addEvent("VISIBILITY_OBSERVATION", schema.SourceServer, schema.AuthorityServer, exposureMS, observerSessionID, profile.PlayerID, expPayload)
						}
					}

				case "visible":
					targetID := syntheticTargets[(slotIdx+2)%len(syntheticTargets)]
					targetSessionID := serverSessionID + ":" + targetID
					bearingRad := rng.Float64() * 2 * math.Pi
					distanceM := round1(22.0 + rng.Float64()*40.0)
					targetX := round1(obsX + math.Sin(bearingRad)*distanceM)
					targetZ := round1(obsZ + math.Cos(bearingRad)*distanceM)
					targetPos := []float64{targetX, obsY, targetZ}
					targetHead := []float64{targetX, round1(obsY + 1.62), targetZ}
					targetTorso := []float64{targetX, round1(obsY + 1.15), targetZ}
					visPayload := map[string]any{
						"observer_player_id":             profile.PlayerID,
						"target_player_id":               targetID,
						"observer_player_session_id":     observerSessionID,
						"target_player_session_id":       targetSessionID,
						"classification":                 "EXPOSED",
						"observer_origin_mode":           "VALIDATED_FIRST_PERSON_HEAD",
						"observer_origin":                obsOrigin,
						"target_head":                    targetHead,
						"target_torso":                   targetTorso,
						"probe_count":                    5,
						"points_attempted":               5,
						"points_clear":                   5,
						"points_hard_blocked":            0,
						"points_ambiguous":               0,
						"bone_validity":                  true,
						"sampling_stream":                "random_opportunity",
						"sampling_policy_version":        defaultSamplingPolicy,
						"sampling_reason":                "prospective_random_pair",
						"observer_eligible_count":        4,
						"observer_inclusion_probability": 0.5,
						"target_eligible_count":          3,
						"target_inclusion_probability":   0.5,
						"risk_set_definition":            "alive_nonself_within_radius",
						"risk_set_complete":              true,
						"queue_admission_probability":    1.0,
						"queue_delay_ms":                 int64(19),
						"scheduler_load_state":           "normal",
						"visibility_policy_version":      defaultVisibilityPolicy,
						"visibility_validation_id":       defaultVisibilityValID,
						"probe_started_ms":               currentMS,
						"probe_completed_ms":             currentMS + 2,
						"map_id":                         cfg.MapID,
						"area_cell":                      areaCell,
						"target_distance_metres":         distanceM,
						"observer_speed_mps":             1.35,
						"observer_stance_id":             0,
						"baseline_weapon_state":          "LOWERED",
						"camera_mode":                    "FIRST_PERSON_SERVER_POLICY",
						"server_population_count":        42,
					}
					if cfg.IncludeEventContext {
						targetCtx := buildWirePlayerContext(targetID, targetSessionID, targetPos, velocityFromYaw(0, 1.2), 0, 1.2, 0, false, "M16A2")
						visPayload["event_context"] = buildWireEventContext(currentMS, profile.PlayerID, observerSessionID, obsPos, obsVel, yawDeg, 1.35, 0, false, profile.WeaponType, targetCtx)
						visPayload["visibility_ray_evidence"] = buildWireRayEvidence(obsOrigin, targetPos, "", "CLEAR")
					}
					addEvent("VISIBILITY_OBSERVATION", schema.SourceServer, schema.AuthorityServer, currentMS, observerSessionID, profile.PlayerID, visPayload)
					if rng.Float64() < 0.75 {
						delay := int64(450 + rng.Intn(1200))
						addEvent("DECISION_EDGE", schema.SourceClient, schema.AuthorityClient, currentMS+delay, observerSessionID, profile.PlayerID, map[string]any{
							"sampling_reason":           "WEAPON_RAISED",
							"event_time_lower_ms":       currentMS + delay - 80,
							"event_time_upper_ms":       currentMS + delay + 80,
							"event_time_estimate_ms":    currentMS + delay,
							"event_time_uncertainty_ms": 80,
							"event_timing_source":       "CLIENT_POLL_INTERVAL",
							"camera_position":           obsOrigin,
							"camera_direction":          unitVectorFromYaw(bearingDeg(obsPos, targetPos)),
						})
					}
				}

				// Space each opportunity > 125s so each hidden opportunity represents a clean encounter/episode boundary.
				currentMS += int64(130_000 + rng.Intn(25_000))
			}

			// Emit one realistic dropped random opportunity per session so data-quality reporting is populated.
			dropPos := []float64{cellAnchors[0][0] + 40, 312.5, cellAnchors[0][1] + 40}
			dropPayload := map[string]any{
				"observer_player_id":         profile.PlayerID,
				"observer_player_session_id": observerSessionID,
				"sampling_stream":            "random_opportunity",
				"sampling_policy_version":    defaultSamplingPolicy,
				"drop_reason":                "scheduler_budget_cap",
				"scheduler_load_state":       "elevated",
				"map_id":                     cfg.MapID,
				"position":                   dropPos,
			}
			if cfg.IncludeEventContext {
				dropPayload["event_context"] = buildWireEventContext(currentMS+5000, profile.PlayerID, observerSessionID, dropPos, []float64{0, 0, 0}, 90, 0, 0, false, profile.WeaponType, nil)
			}
			addEvent("SAMPLING_OPPORTUNITY_DROPPED", schema.SourceServer, schema.AuthorityServer, currentMS+5000, observerSessionID, profile.PlayerID, dropPayload)
		}

		// Sort events chronologically within the server session and re-assign server sequence numbers cleanly.
		sort.SliceStable(events, func(i, j int) bool {
			return events[i].ServerTimeMS < events[j].ServerTimeMS
		})
		for idx := range events {
			events[idx].ServerSequence = uint64(idx + 1)
			events[idx].SourceEventID = fmt.Sprintf("%s:%d", serverSessionID, idx+1)
		}

		// Chunk into schema-valid batches (<= MaxEventsPerBatch).
		const chunkSize = 200
		var batchSeq uint64
		for start := 0; start < len(events); start += chunkSize {
			end := start + chunkSize
			if end > len(events) {
				end = len(events)
			}
			batchSeq++
			chunk := append([]schema.Event(nil), events[start:end]...)
			batches = append(batches, schema.Batch{
				SchemaVersion:     schema.Version1,
				ServerID:          cfg.ServerID,
				ServerSessionID:   serverSessionID,
				BatchSequence:     batchSeq,
				ServerTimeMS:      chunk[len(chunk)-1].ServerTimeMS,
				CollectorVersion:  defaultCollectorVersion,
				DayZBuild:         "synthetic-1.26-eval",
				ConfigurationHash: "synth-" + shortHash(fmt.Sprintf("%s:%d", cfg.Scenario, cfg.Seed)),
				Events:            chunk,
			})
		}
	}

	return batches, nil
}

func analyzeBatches(batches []schema.Batch, cfg Config, archetypes map[string]playerArchetype) (*Result, error) {
	built, err := observations.Build(batches, observations.DefaultConfig())
	if err != nil {
		return nil, fmt.Errorf("build observations: %w", err)
	}
	if err := cues.Enrich(built, batches, cues.DefaultConfig()); err != nil {
		return nil, fmt.Errorf("enrich audio cues: %w", err)
	}

	// Index raw events by SourceEventID for incident & explorer reconstruction.
	type indexedEvent struct {
		batch   schema.Batch
		event   schema.Event
		payload map[string]any
	}
	eventByID := make(map[string]indexedEvent)
	totalEvents := 0
	droppedCount := 0
	for _, batch := range batches {
		for _, event := range batch.Events {
			totalEvents++
			if event.EventType == "SAMPLING_OPPORTUNITY_DROPPED" {
				droppedCount++
			}
			id := event.SourceEventID
			if id == "" {
				id = fmt.Sprintf("%s:%d", batch.ServerSessionID, event.ServerSequence)
			}
			var fields map[string]any
			if len(event.Payload) > 0 {
				_ = json.Unmarshal(event.Payload, &fields)
			}
			if fields == nil {
				fields = map[string]any{}
			}
			eventByID[id] = indexedEvent{batch: batch, event: event, payload: fields}
		}
	}

	players := map[string]map[string]struct{}{}
	quality := DataQuality{
		BatchCount:                    len(batches),
		EventCount:                    totalEvents,
		ObservationCount:              len(built),
		DroppedRandomOpportunityCount: droppedCount,
	}
	for _, obs := range built {
		playerID := playerIDFromSession(obs.ObserverPlayerSessionID)
		if players[playerID] == nil {
			players[playerID] = map[string]struct{}{}
		}
		players[playerID][obs.ObserverPlayerSessionID] = struct{}{}
		if obs.StrongHiddenEligible {
			quality.StrongHiddenObservationCount++
		}
		if obs.ControlEligible {
			quality.NeutralControlObservationCount++
		}
		if obs.PositiveControlEligible {
			quality.VisiblePositiveControlCount++
		}
		if (obs.CueClass == "KNOWN" || obs.CueClass == "PLAUSIBLE") && countAudioFacts(obs.CueFacts) > 0 {
			quality.AudioExplanatoryObservationCount++
		}
		for _, fact := range obs.CueFacts {
			switch fact.CueType {
			case "GUNSHOT_AUDIO_OPPORTUNITY":
				quality.GunshotCueCount++
			case "FOOTSTEP_AUDIO_OPPORTUNITY":
				quality.FootstepCueCount++
			}
		}
	}
	if quality.StrongHiddenObservationCount == 0 {
		quality.Limitations = append(quality.Limitations, "no validated first-person robust-occlusion observations; no hidden-awareness effect can be promoted")
	}
	if quality.NeutralControlObservationCount == 0 {
		quality.Limitations = append(quality.Limitations, "no neutral no-relevant-target controls were available; readiness lift cannot be estimated")
	}
	quality.Limitations = append(quality.Limitations,
		"strictly synthetic replay telemetry: contains zero real player PII or live server evidence",
		"audio cues estimate audibility opportunities, not proof that a player heard a sound",
		"review tiers prioritize manual investigation and are never cheat probabilities or verdicts",
	)

	var playerIDs []string
	for playerID := range players {
		playerIDs = append(playerIDs, playerID)
	}
	sort.Strings(playerIDs)

	matchedStrata := features.BuildMatchedStrata(built)
	negativeControls := features.RunNegativeControls(matchedStrata, 0.05)

	generatedAt := time.Date(2026, 6, 1, 16, 0, 0, 0, time.UTC)
	runID := "algorithm_" + shortHash(fmt.Sprintf("%s:%d:%d:%d", cfg.Scenario, cfg.Seed, len(built), len(playerIDs)))
	algorithmRun := review.AlgorithmRun{
		RunID:  runID,
		Status: "COMPLETED",
		AlgorithmVersions: map[string]string{
			"simulator":         Version,
			"builder":           observations.BuilderVersion,
			"cue_ledger":        cues.LedgerVersion,
			"matching":          features.MatchingPolicyVersion,
			"readiness":         features.ReadinessAlgorithmVersion,
			"conditional_logit": features.ConditionalLogitVersion,
			"stability":         features.StabilityAlgorithmVersion,
			"sector":            features.SectorAlgorithmVersion,
			"pre_exposure":      features.PreExposureAlgorithmVersion,
			"ranking":           ranking.PolicyVersion,
			"negative_controls": features.ValidationAlgorithmVersion,
		},
		Diagnostics: map[string]any{
			"scenario":          cfg.Scenario,
			"seed":              cfg.Seed,
			"observation_count": len(built),
			"matched_strata":    len(matchedStrata),
			"negative_controls": negativeControls,
		},
		CreatedAt: generatedAt,
	}

	// Group matched control IDs per observation from matched strata.
	matchedControlsByObs := map[string][]map[string]any{}
	for _, stratum := range matchedStrata {
		for _, obs := range stratum.Observations {
			if !obs.StrongHiddenEligible {
				continue
			}
			for _, other := range stratum.Observations {
				if other.ObservationID != obs.ObservationID && other.ControlEligible {
					matchedControlsByObs[obs.ObservationID] = append(matchedControlsByObs[obs.ObservationID], map[string]any{
						"observation_id":   other.ObservationID,
						"started_ms":       other.StartedMS,
						"area_cell":        other.AreaCell,
						"outcome_observed": other.OutcomeObserved,
						"control_kind":     other.ControlKind,
						"stratum_id":       stratum.StratumID,
						"control_quality":  stratum.ControlQuality,
					})
				}
			}
		}
	}

	// Build explorer repository first so incidents can attach nearby spatial replay frames.
	explorerRepo := buildExplorerRepository(batches)

	var candidates []CandidateAnalysis
	var reviewCandidates []review.Candidate
	var reviewIncidents []review.Incident
	var incidents []IncidentDetail
	incidentIndex := map[string]IncidentDetail{}

	for _, playerID := range playerIDs {
		var sessions []string
		for sessionID := range players[playerID] {
			sessions = append(sessions, sessionID)
		}
		sort.Strings(sessions)
		sessionSet := map[string]struct{}{}
		for _, s := range sessions {
			sessionSet[s] = struct{}{}
		}

		readiness := features.EstimateReadinessForSessions(playerID, sessions, built, 5, 5)
		matched := features.FitConditionalLogitForSessions(playerID, sessions, matchedStrata)
		stability := features.LeaveOneSessionOut(playerID, sessions, built, 5, 5)
		sector := features.EstimateConcealedSectorForSessions(sessions, batches)
		preExposure := estimatePreExposureForSessions(sessions, built)
		decision := ranking.ApplyValidatedEvidence(readiness, matched, stability, negativeControls, ranking.DefaultGates())

		candidateID := "candidate_" + shortHash(runID+":"+playerID)
		caseID := "case_" + shortHash(candidateID)

		var incidentIDs []string
		audioCuesForPlayer := 0
		for _, obs := range built {
			if _, ok := sessionSet[obs.ObserverPlayerSessionID]; !ok {
				continue
			}
			if !obs.StrongHiddenEligible && !obs.ControlEligible {
				continue
			}
			// Include all strong hidden observations and up to 4 neutral control samples per player for side-by-side comparison.
			if obs.ControlEligible && len(incidentIDs) >= 28 {
				continue
			}
			if obs.StrongHiddenEligible {
				incidentIDs = append(incidentIDs, obs.ObservationID)
			}
			audioCuesForPlayer += countAudioFacts(obs.CueFacts)

			var primaryEvent indexedEvent
			if len(obs.SourceEventIDs) > 0 {
				primaryEvent = eventByID[obs.SourceEventIDs[0]]
			}
			blocker, _ := primaryEvent.payload["blocker_type"].(string)
			cueFactMaps := make([]map[string]any, 0, len(obs.CueFacts))
			cueTypes := make([]string, 0, len(obs.CueFacts))
			var overlays []AudioOverlay
			for _, fact := range obs.CueFacts {
				cueTypes = append(cueTypes, fact.CueType)
				parsedDetails := map[string]any{}
				if json.Unmarshal([]byte(fact.Details), &parsedDetails) != nil {
					parsedDetails = map[string]any{"raw": fact.Details}
				}
				cueFactMaps = append(cueFactMaps, map[string]any{
					"cue_type":         fact.CueType,
					"source_event_id":  fact.SourceEventID,
					"occurred_ms":      fact.OccurredMS,
					"source_authority": fact.SourceAuthority,
					"details":          parsedDetails,
				})
				if srcEv, ok := eventByID[fact.SourceEventID]; ok {
					if pt, ok := parseSpatialPoint(srcEv.payload["position"]); ok {
						audibility, _ := parsedDetails["audibility"].(string)
						distM, _ := parsedDetails["distance_metres"].(float64)
						likelyM, _ := parsedDetails["likely_range_metres"].(float64)
						maxM, _ := parsedDetails["maximum_range_metres"].(float64)
						overlays = append(overlays, AudioOverlay{
							CueType:       fact.CueType,
							Audibility:    audibility,
							OccurredMS:    fact.OccurredMS,
							SourcePos:     pt,
							DistanceM:     distM,
							LikelyRangeM:  likelyM,
							MaximumRangeM: maxM,
							Summary:       fmt.Sprintf("%s (%s, %.1fm)", strings.ReplaceAll(fact.CueType, "_", " "), audibility, distM),
						})
					}
				}
			}

			evCtx := parseEventContext(primaryEvent.payload["event_context"])
			startCtx := parseEventContext(primaryEvent.payload["occlusion_start_event_context"])
			rayEv := parseRayEvidence(primaryEvent.payload["visibility_ray_evidence"])
			startRayEv := parseRayEvidence(primaryEvent.payload["occlusion_start_ray_evidence"])

			frames := buildReplayFrames(obs, primaryEvent.payload, evCtx, startCtx, explorerRepo.Entries[obs.ObserverPlayerSessionID])

			revInc := review.Incident{
				IncidentID:     obs.ObservationID,
				CandidateID:    candidateID,
				SourceEventIDs: append([]string(nil), obs.SourceEventIDs...),
				VisibilityEvidence: map[string]any{
					"classification":           obs.VisibilityClass,
					"observer_origin_mode":     obs.ObserverOriginMode,
					"visibility_validation_id": obs.VisibilityValidationID,
					"occlusion_duration_ms":    obs.OcclusionDurationMS,
					"blocker_type":             blocker,
					"distance_band":            obs.DistanceBand,
					"area_cell":                obs.AreaCell,
					"authority":                obs.VisibilityAuthority,
				},
				CueFacts: cueFactMaps,
				TimingUncertainty: map[string]any{
					"started_ms":             obs.StartedMS,
					"closed_ms":              obs.ClosedMS,
					"queue_delay_ms":         obs.QueueDelayMS,
					"outcome_observed":       obs.OutcomeObserved,
					"outcome_lower_ms":       obs.OutcomeLowerMS,
					"outcome_upper_ms":       obs.OutcomeUpperMS,
					"outcome_uncertainty_ms": obs.OutcomeUncertaintyMS,
					"outcome_timing_source":  obs.OutcomeTimingSource,
					"first_exposure_lower":   obs.FirstExposureLowerMS,
					"first_exposure_upper":   obs.FirstExposureUpperMS,
					"exposure_censored":      obs.ExposureWindowCensored,
				},
				MatchedControls: matchedControlsByObs[obs.ObservationID],
				UncertaintyNotes: []string{
					"Synthetic telemetry replay observation for operator evaluation.",
					"Audio cues describe server-derived audibility opportunities, not proof of hearing.",
				},
			}
			reviewIncidents = append(reviewIncidents, revInc)

			detail := IncidentDetail{
				Summary: IncidentSummary{
					IncidentID:          obs.ObservationID,
					CandidateID:         candidateID,
					PlayerID:            playerID,
					PlayerSessionID:     obs.ObserverPlayerSessionID,
					TargetPlayerID:      playerIDFromSession(obs.TargetPlayerSessionID),
					StartedMS:           obs.StartedMS,
					VisibilityClass:     obs.VisibilityClass,
					CueClass:            obs.CueClass,
					OutcomeObserved:     obs.OutcomeObserved,
					StrongHidden:        obs.StrongHiddenEligible,
					ControlEligible:     obs.ControlEligible,
					OcclusionDurationMS: obs.OcclusionDurationMS,
					DistanceBand:        obs.DistanceBand,
					AreaCell:            obs.AreaCell,
					BlockerType:         blocker,
					CueTypes:            cueTypes,
				},
				Observation:                obs,
				ReviewIncident:             revInc,
				EventContext:               evCtx,
				OcclusionStartEventContext: startCtx,
				RayEvidence:                rayEv,
				OcclusionStartRayEvidence:  startRayEv,
				AudioOverlays:              overlays,
				ReplayFrames:               frames,
			}
			incidents = append(incidents, detail)
			incidentIndex[obs.ObservationID] = detail
		}

		controlQuality := 0.0
		if matched.Converged && !matched.Separated {
			controlQuality = 1.0
		} else if matched.UsefulStrata > 0 {
			controlQuality = 0.5
		}
		revCand := review.Candidate{
			CandidateID:               candidateID,
			PlayerID:                  playerID,
			ReviewPriority:            string(decision.Tier),
			ReadinessEffect:           readiness.ReadinessLift,
			ReadinessLowerBound:       readiness.ReadinessLiftLowerBound,
			SectorSelectionEffect:     sector.ObservedConcentration - sector.NullMean,
			PreExposureEffect:         preExposure.PreExposureRateLower,
			IndependentSessionCount:   readiness.IndependentSessionCount,
			IndependentEncounterCount: readiness.IndependentEncounterCount,
			IndependentTargetCount:    readiness.IndependentTargetCount,
			AuthorityQuality:          1.0,
			ControlQuality:            controlQuality,
			TelemetryCompleteness:     0.95,
			PolicyVersions:            algorithmRun.AlgorithmVersions,
			Limitations:               quality.Limitations,
			IncidentIDs:               incidentIDs,
			ServerID:                  cfg.ServerID,
			CameraMode:                "FIRST_PERSON_SERVER_POLICY",
			SquadStatus:               "UNKNOWN_SYNTHETIC",
			FeatureFamily:             "hidden-threat-readiness",
			CreatedAt:                 generatedAt,
		}
		reviewCandidates = append(reviewCandidates, revCand)

		archName := "replayed_raw_player"
		archSummary := "Player reconstructed from immutable telemetry batches."
		if profile, ok := archetypes[playerID]; ok {
			archName = profile.Archetype
			archSummary = profile.Summary
		}

		candidates = append(candidates, CandidateAnalysis{
			CandidateID:      candidateID,
			CaseID:           caseID,
			PlayerID:         playerID,
			Archetype:        archName,
			ArchetypeSummary: archSummary,
			PlayerSessions:   sessions,
			Readiness:        readiness,
			MatchedModel:     matched,
			Stability:        stability,
			NegativeControls: negativeControls,
			SectorSelection:  sector,
			PreExposure:      preExposure,
			ReviewPriority:   decision,
			ReviewCandidate:  revCand,
			IncidentCount:    len(incidentIDs),
			AudioCueCount:    audioCuesForPlayer,
		})
	}

	// Sort candidates by review tier priority descending, then readiness lift lower bound descending.
	sort.SliceStable(candidates, func(i, j int) bool {
		ri, rj := tierRank(candidates[i].ReviewPriority.Tier), tierRank(candidates[j].ReviewPriority.Tier)
		if ri != rj {
			return ri > rj
		}
		if candidates[i].Readiness.ReadinessLiftLowerBound != candidates[j].Readiness.ReadinessLiftLowerBound {
			return candidates[i].Readiness.ReadinessLiftLowerBound > candidates[j].Readiness.ReadinessLiftLowerBound
		}
		return candidates[i].PlayerID < candidates[j].PlayerID
	})

	reviewRepo := review.NewMemoryRepository(reviewCandidates, reviewIncidents)
	reviewRepo.PutAlgorithmRun(algorithmRun)
	for _, cand := range candidates {
		reviewRepo.PutCase(review.Case{
			CaseID:      cand.CaseID,
			CandidateID: cand.CandidateID,
			Status:      "OPEN",
			CreatedAt:   generatedAt,
		})
	}

	return &Result{
		Config:           cfg,
		SimulatorVersion: Version,
		GeneratedAt:      generatedAt,
		Batches:          batches,
		Observations:     built,
		MatchedStrata:    matchedStrata,
		NegativeControls: negativeControls,
		Candidates:       candidates,
		Incidents:        incidents,
		IncidentIndex:    incidentIndex,
		DataQuality:      quality,
		AlgorithmRun:     algorithmRun,
		Explorer:         explorerRepo,
		Review:           reviewRepo,
	}, nil
}

func buildExplorerRepository(batches []schema.Batch) *explorer.MemoryRepository {
	sessions := map[string]*explorer.Session{}
	entriesBySession := map[string][]explorer.Entry{}

	for _, batch := range batches {
		for _, ev := range batch.Events {
			var payload map[string]any
			if len(ev.Payload) > 0 {
				_ = json.Unmarshal(ev.Payload, &payload)
			}
			if payload == nil {
				payload = map[string]any{}
			}
			id := ev.SourceEventID
			if id == "" {
				id = fmt.Sprintf("%s:%d", batch.ServerSessionID, ev.ServerSequence)
			}
			related := collectRelatedSessions(ev.PlayerSessionID, payload)
			entry := explorer.Entry{
				SourceEventID:     id,
				EventType:         ev.EventType,
				Source:            string(ev.Source),
				Authority:         string(ev.SourceAuthority),
				ServerTimeMS:      ev.ServerTimeMS,
				ServerReceiveMS:   ev.ServerReceiveMS,
				PlayerSessionID:   ev.PlayerSessionID,
				RelatedSessionIDs: related,
				Summary:           summarizeEvent(ev.EventType, payload),
				Payload:           payload,
			}

			if ev.PlayerSessionID != "" {
				ensureSession(sessions, ev.PlayerSessionID, ev.PlayerID, batch.ServerID, batch.ServerSessionID, ev.ServerTimeMS)
				entriesBySession[ev.PlayerSessionID] = append(entriesBySession[ev.PlayerSessionID], entry)
			}
			for _, rel := range related {
				if rel != "" && rel != ev.PlayerSessionID {
					// Include related context entries when the observer session already exists or will exist.
					entriesBySession[rel] = append(entriesBySession[rel], entry)
				}
			}
		}
	}

	sessionList := make([]explorer.Session, 0, len(sessions))
	for _, s := range sessions {
		s.EventCount = len(entriesBySession[s.PlayerSessionID])
		sessionList = append(sessionList, *s)
	}
	sort.Slice(sessionList, func(i, j int) bool {
		if sessionList[i].StartedMS != sessionList[j].StartedMS {
			return sessionList[i].StartedMS > sessionList[j].StartedMS
		}
		return sessionList[i].PlayerSessionID < sessionList[j].PlayerSessionID
	})

	return &explorer.MemoryRepository{
		Sessions: sessionList,
		Entries:  entriesBySession,
	}
}

func ensureSession(sessions map[string]*explorer.Session, playerSessionID, playerID, serverID, serverSessionID string, timeMS int64) {
	if playerID == "" {
		playerID = playerIDFromSession(playerSessionID)
	}
	existing, ok := sessions[playerSessionID]
	if !ok {
		end := timeMS
		sessions[playerSessionID] = &explorer.Session{
			PlayerSessionID: playerSessionID,
			DurablePlayerID: playerID,
			ServerID:        serverID,
			ServerSessionID: serverSessionID,
			StartedMS:       timeMS,
			EndedMS:         &end,
		}
		return
	}
	if timeMS < existing.StartedMS {
		existing.StartedMS = timeMS
	}
	if existing.EndedMS == nil || timeMS > *existing.EndedMS {
		end := timeMS
		existing.EndedMS = &end
	}
}

func collectRelatedSessions(actorSession string, payload map[string]any) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, key := range []string{"observer_player_session_id", "target_player_session_id"} {
		if val, ok := payload[key].(string); ok && val != "" && val != actorSession {
			if _, exists := seen[val]; !exists {
				seen[val] = struct{}{}
				out = append(out, val)
			}
		}
	}
	return out
}

func summarizeEvent(eventType string, payload map[string]any) string {
	switch eventType {
	case "VISIBILITY_OBSERVATION":
		cls, _ := payload["classification"].(string)
		target, _ := payload["target_player_id"].(string)
		blocker, _ := payload["blocker_type"].(string)
		if blocker != "" {
			return fmt.Sprintf("%s vs %s (%s)", cls, target, blocker)
		}
		return fmt.Sprintf("%s vs %s", cls, target)
	case "SAMPLING_OPPORTUNITY":
		cls, _ := payload["classification"].(string)
		return fmt.Sprintf("Neutral opportunity (%s)", cls)
	case "SAMPLING_OPPORTUNITY_DROPPED":
		reason, _ := payload["drop_reason"].(string)
		return fmt.Sprintf("Dropped opportunity (%s)", reason)
	case "DECISION_EDGE":
		reason, _ := payload["sampling_reason"].(string)
		return fmt.Sprintf("Client transition: %s", reason)
	case "SHOT_FIRED_SERVER":
		weapon, _ := payload["weapon_type"].(string)
		return fmt.Sprintf("Server gunshot (%s)", weapon)
	case "MOVEMENT_AUDIO_OPPORTUNITY":
		state, _ := payload["movement_state"].(string)
		surface, _ := payload["surface_type"].(string)
		return fmt.Sprintf("Movement audio (%s on %s)", state, surface)
	case "PLAYER_SNAPSHOT":
		area, _ := payload["area_cell"].(string)
		return fmt.Sprintf("Authoritative snapshot (cell %s)", area)
	default:
		return eventType
	}
}

func buildReplayFrames(obs observations.Observation, primaryPayload map[string]any, evCtx, startCtx *EventContextSnapshot, sessionEntries []explorer.Entry) []ReplayFrame {
	var frames []ReplayFrame
	if startCtx != nil {
		var tgt *SpatialPoint
		if startCtx.Target != nil {
			p := startCtx.Target.Position
			tgt = &p
		}
		frames = append(frames, ReplayFrame{
			TimeMS:           startCtx.CapturedMS,
			Label:            "Occlusion start probe",
			EventType:        "OCCLUSION_START_PROBE",
			Authority:        "A",
			ObserverPosition: startCtx.Observer.Position,
			ObserverYawDeg:   startCtx.Observer.Orientation.X,
			WeaponRaised:     startCtx.Observer.WeaponRaised,
			TargetPosition:   tgt,
		})
	}

	windowStart := obs.StartedMS - 10_000
	windowEnd := obs.ClosedMS + 5_000
	var baseObs SpatialPoint
	var baseYaw float64
	var baseTarget *SpatialPoint
	if evCtx != nil {
		baseObs = evCtx.Observer.Position
		baseYaw = evCtx.Observer.Orientation.X
		if evCtx.Target != nil {
			p := evCtx.Target.Position
			baseTarget = &p
		}
	} else if p, ok := parseSpatialPoint(primaryPayload["observer_origin"]); ok {
		baseObs = p
	}
	if baseTarget == nil {
		if p, ok := parseSpatialPoint(primaryPayload["target_head"]); ok {
			baseTarget = &p
		}
	}

	for _, entry := range sessionEntries {
		if entry.ServerTimeMS < windowStart || entry.ServerTimeMS > windowEnd {
			continue
		}
		if entry.PlayerSessionID != obs.ObserverPlayerSessionID {
			continue
		}
		pos := baseObs
		if p, ok := parseSpatialPoint(entry.Payload["position"]); ok {
			pos = p
		} else if p, ok := parseSpatialPoint(entry.Payload["observer_origin"]); ok {
			pos = p
		}
		yaw := baseYaw
		if dir, ok := parseSpatialPoint(entry.Payload["camera_direction"]); ok && (dir.X != 0 || dir.Z != 0) {
			yaw = math.Mod(math.Atan2(dir.X, dir.Z)*180/math.Pi+360, 360)
		} else if orient, ok := parseSpatialPoint(entry.Payload["orientation"]); ok {
			yaw = orient.X
		}
		raised := false
		if reason, _ := entry.Payload["sampling_reason"].(string); reason == "WEAPON_RAISED" || reason == "ADS_ENTERED" || reason == "OPTICS_ENTERED" {
			raised = true
		}
		tgt := baseTarget
		if p, ok := parseSpatialPoint(entry.Payload["target_head"]); ok {
			copyP := p
			tgt = &copyP
		}
		frames = append(frames, ReplayFrame{
			TimeMS:           entry.ServerTimeMS,
			Label:            entry.Summary,
			EventType:        entry.EventType,
			Authority:        entry.Authority,
			ObserverPosition: pos,
			ObserverYawDeg:   round1(yaw),
			WeaponRaised:     raised,
			TargetPosition:   tgt,
		})
	}
	sort.SliceStable(frames, func(i, j int) bool { return frames[i].TimeMS < frames[j].TimeMS })
	return frames
}

func buildWirePlayerContext(playerID, sessionID string, pos, vel []float64, yawDeg, speed float64, stanceID int, raised bool, item string) map[string]any {
	state := "STOPPED"
	heading := []float64{0, 0, 0}
	if speed >= 0.25 {
		state = "MOVING"
		heading = unitVectorFromYaw(yawDeg)
	}
	return map[string]any{
		"player_id":             playerID,
		"player_session_id":     sessionID,
		"position":              pos,
		"velocity":              vel,
		"orientation":           []float64{yawDeg, 0, 0},
		"movement_heading":      heading,
		"movement_speed_mps":    round1(speed),
		"stance_id":             stanceID,
		"movement_state":        state,
		"alive":                 true,
		"unconscious":           false,
		"weapon_raised":         raised,
		"item_in_hands_type_id": item,
	}
}

func buildWireEventContext(capturedMS int64, obsID, obsSession string, obsPos, obsVel []float64, obsYaw, obsSpeed float64, stance int, raised bool, item string, target map[string]any) map[string]any {
	ctx := map[string]any{
		"version":     "v1",
		"captured_ms": capturedMS,
		"observer":    buildWirePlayerContext(obsID, obsSession, obsPos, obsVel, obsYaw, obsSpeed, stance, raised, item),
	}
	if target != nil {
		ctx["target"] = target
	}
	return ctx
}

func buildWireRayEvidence(origin, targetPos []float64, blocker, result string) map[string]any {
	offsets := []struct {
		name       string
		dx, dy, dz float64
		fraction   float64
		component  int
	}{
		{"HEAD", 0.0, 1.62, 0.0, 0.52, 4},
		{"TORSO", 0.0, 1.15, 0.0, 0.50, 3},
		{"PELVIS", 0.0, 0.85, 0.0, 0.49, 2},
		{"LEFT_UPPER", -0.28, 1.25, 0.12, 0.51, 5},
		{"RIGHT_UPPER", 0.28, 1.25, -0.12, 0.53, 6},
	}
	points := make([]map[string]any, 0, len(offsets))
	for _, spec := range offsets {
		dest := []float64{round1(targetPos[0] + spec.dx), round1(targetPos[1] + spec.dy), round1(targetPos[2] + spec.dz)}
		dx, dy, dz := dest[0]-origin[0], dest[1]-origin[1], dest[2]-origin[2]
		totalDist := math.Sqrt(dx*dx + dy*dy + dz*dz)
		frac := 1.0
		objType := "SurvivorM_Synthetic"
		blockerType := ""
		if result != "CLEAR" {
			frac = spec.fraction
			objType = blocker
			blockerType = blocker
		}
		contactPos := []float64{
			round1(origin[0] + dx*frac),
			round1(origin[1] + dy*frac),
			round1(origin[2] + dz*frac),
		}
		contactDir := []float64{0, 1, 0}
		if totalDist > 0.001 {
			contactDir = []float64{round2(-dx / totalDist), 0, round2(-dz / totalDist)}
		}
		points = append(points, map[string]any{
			"point_name":              spec.name,
			"ray_origin":              origin,
			"ray_destination":         dest,
			"result":                  result,
			"contact_present":         true,
			"contact_position":        contactPos,
			"contact_direction":       contactDir,
			"contact_distance_metres": round1(totalDist * frac),
			"contact_component":       spec.component,
			"contact_hierarchy_level": 0,
			"contact_object_type":     objType,
			"blocker_type":            blockerType,
		})
	}
	return map[string]any{
		"version": "v1",
		"points":  points,
	}
}

func parseEventContext(raw any) *EventContextSnapshot {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	snap := &EventContextSnapshot{}
	snap.Version, _ = obj["version"].(string)
	if v, ok := number(obj["captured_ms"]); ok {
		snap.CapturedMS = int64(v)
	}
	if obsMap, ok := obj["observer"].(map[string]any); ok {
		snap.Observer = parseActorContext(obsMap)
	}
	if tgtMap, ok := obj["target"].(map[string]any); ok {
		actor := parseActorContext(tgtMap)
		snap.Target = &actor
	}
	return snap
}

func parseActorContext(obj map[string]any) ActorContext {
	var a ActorContext
	a.PlayerID, _ = obj["player_id"].(string)
	a.PlayerSessionID, _ = obj["player_session_id"].(string)
	a.Position, _ = parseSpatialPoint(obj["position"])
	a.Velocity, _ = parseSpatialPoint(obj["velocity"])
	a.Orientation, _ = parseSpatialPoint(obj["orientation"])
	a.MovementHeading, _ = parseSpatialPoint(obj["movement_heading"])
	a.MovementSpeed, _ = number(obj["movement_speed_mps"])
	if v, ok := number(obj["stance_id"]); ok {
		a.StanceID = int(v)
	}
	a.MovementState, _ = obj["movement_state"].(string)
	a.Alive, _ = obj["alive"].(bool)
	a.Unconscious, _ = obj["unconscious"].(bool)
	a.WeaponRaised, _ = obj["weapon_raised"].(bool)
	a.ItemInHands, _ = obj["item_in_hands_type_id"].(string)
	return a
}

func parseRayEvidence(raw any) *RayEvidenceSet {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	set := &RayEvidenceSet{}
	set.Version, _ = obj["version"].(string)
	list, _ := obj["points"].([]any)
	for _, item := range list {
		pm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		var pt RayPointEvidence
		pt.PointName, _ = pm["point_name"].(string)
		pt.RayOrigin, _ = parseSpatialPoint(pm["ray_origin"])
		pt.RayDestination, _ = parseSpatialPoint(pm["ray_destination"])
		pt.Result, _ = pm["result"].(string)
		pt.ContactPresent, _ = pm["contact_present"].(bool)
		pt.ContactPosition, _ = parseSpatialPoint(pm["contact_position"])
		pt.ContactDirection, _ = parseSpatialPoint(pm["contact_direction"])
		pt.ContactDistanceMetres, _ = number(pm["contact_distance_metres"])
		if v, ok := number(pm["contact_component"]); ok {
			pt.ContactComponent = int(v)
		}
		if v, ok := number(pm["contact_hierarchy_level"]); ok {
			pt.ContactHierarchyLevel = int(v)
		}
		pt.ContactObjectType, _ = pm["contact_object_type"].(string)
		pt.BlockerType, _ = pm["blocker_type"].(string)
		set.Points = append(set.Points, pt)
	}
	return set
}

func parseSpatialPoint(value any) (SpatialPoint, bool) {
	if items, ok := value.([]any); ok && len(items) >= 3 {
		x, okX := number(items[0])
		y, okY := number(items[1])
		z, okZ := number(items[2])
		return SpatialPoint{X: x, Y: y, Z: z}, okX && okY && okZ
	}
	if items, ok := value.([]float64); ok && len(items) >= 3 {
		return SpatialPoint{X: items[0], Y: items[1], Z: items[2]}, true
	}
	return SpatialPoint{}, false
}

func number(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	default:
		return 0, false
	}
}

func velocityFromYaw(yawDeg, speed float64) []float64 {
	u := unitVectorFromYaw(yawDeg)
	return []float64{round2(u[0] * speed), 0, round2(u[2] * speed)}
}

func unitVectorFromYaw(yawDeg float64) []float64 {
	rad := yawDeg * math.Pi / 180.0
	return []float64{round3(math.Sin(rad)), 0, round3(math.Cos(rad))}
}

func bearingDeg(from, to []float64) float64 {
	deg := math.Atan2(to[0]-from[0], to[2]-from[2]) * 180.0 / math.Pi
	if deg < 0 {
		deg += 360.0
	}
	return deg
}

func estimatePreExposureForSessions(sessionIDs []string, built []observations.Observation) features.PreExposureResult {
	eligible := map[string]struct{}{}
	for _, id := range sessionIDs {
		eligible[id] = struct{}{}
	}
	var incidents []features.PreExposureIncident
	for _, observation := range built {
		if _, ok := eligible[observation.ObserverPlayerSessionID]; !ok || observation.FirstExposureMS == 0 || !observation.StrongHiddenEligible || !observation.Independent || observation.CueClass != "UNEXPLAINED_IN_CAPTURED_DATA" {
			continue
		}
		incidents = append(incidents, features.PreExposureIncident{
			ReadinessLowerMS: observation.OutcomeLowerMS,
			ReadinessUpperMS: observation.OutcomeUpperMS,
			ExposureLowerMS:  observation.FirstExposureLowerMS,
			ExposureUpperMS:  observation.FirstExposureUpperMS,
			Censored:         observation.ExposureWindowCensored,
		})
	}
	return features.EstimatePreExposure(incidents)
}

func playerIDFromSession(playerSessionID string) string {
	if index := strings.LastIndex(playerSessionID, ":"); index >= 0 {
		return playerSessionID[index+1:]
	}
	return playerSessionID
}

func countAudioFacts(input []observations.CueFact) int {
	count := 0
	for _, fact := range input {
		if fact.CueType == "GUNSHOT_AUDIO_OPPORTUNITY" || fact.CueType == "FOOTSTEP_AUDIO_OPPORTUNITY" {
			count++
		}
	}
	return count
}

func tierRank(tier ranking.Tier) int {
	switch tier {
	case ranking.HighPriority:
		return 4
	case ranking.Review:
		return 3
	case ranking.Monitor:
		return 2
	default:
		return 1
	}
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
