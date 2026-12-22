(() => {
  const state = {
    data: null,
    tierFilter: "",
    selectedPlayerID: "",
    selectedIncidentID: "",
    selectedIncidentDetail: null,
    activeTab: "evidence",
    timeline: null,
  };

  const $ = (id) => document.getElementById(id);

  function fmtPct(v) {
    return Number.isFinite(v) ? `${(v * 100).toFixed(1)}%` : "—";
  }

  function fmtSigned(v) {
    if (!Number.isFinite(v)) return "—";
    return `${v >= 0 ? "+" : ""}${(v * 100).toFixed(1)} pp`;
  }

  function fmtTime(ms) {
    if (!ms) return "—";
    if (ms > 1_000_000_000_000) {
      return new Date(ms).toISOString().slice(11, 19) + "Z";
    }
    const s = Math.max(0, Math.floor(ms / 1000));
    return `T+${String(Math.floor(s / 60)).padStart(2, "0")}:${String(s % 60).padStart(2, "0")}`;
  }

  function showToast(msg) {
    const el = $("toast");
    el.textContent = msg;
    el.classList.remove("hidden");
    clearTimeout(el._t);
    el._t = setTimeout(() => el.classList.add("hidden"), 4000);
  }

  async function fetchJSON(url, options = {}) {
    const res = await fetch(url, options);
    const body = await res.json().catch(() => ({}));
    if (!res.ok) {
      throw new Error(body.error || `Request failed (${res.status})`);
    }
    return body;
  }

  async function boot() {
    window.SandboxCanvas?.init();
    bindEvents();
    try {
      const data = await fetchJSON("/api/sandbox/state");
      applyState(data);
    } catch (err) {
      showToast(err.message);
    }
  }

  function bindEvents() {
    $("replay-form").addEventListener("submit", async (e) => {
      e.preventDefault();
      const btn = $("run-replay");
      btn.disabled = true;
      btn.textContent = "Replaying…";
      try {
        const payload = {
          scenario: $("cfg-scenario").value,
          seed: Number($("cfg-seed").value) || 42,
          sessions_per_player: Number($("cfg-sessions").value) || 4,
          trials_per_session: Number($("cfg-trials").value) || 10,
          include_event_context: true,
        };
        const data = await fetchJSON("/api/sandbox/replay", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(payload),
        });
        state.selectedPlayerID = "";
        state.selectedIncidentID = "";
        applyState(data);
        showToast(`Replayed "${payload.scenario}" (seed ${payload.seed}): ${data.data_quality.observation_count} observations`);
      } catch (err) {
        showToast(err.message);
      } finally {
        btn.disabled = false;
        btn.textContent = "Run Replay";
      }
    });

    $("tier-filters").addEventListener("click", (e) => {
      const btn = e.target.closest("[data-tier]");
      if (!btn) return;
      state.tierFilter = btn.dataset.tier || "";
      for (const chip of $("tier-filters").querySelectorAll(".chip")) {
        chip.classList.toggle("active", chip === btn);
      }
      renderCandidateQueue();
    });

    $("queue-search").addEventListener("input", renderCandidateQueue);

    document.querySelectorAll(".tab").forEach((tab) => {
      tab.addEventListener("click", () => switchTab(tab.dataset.tab));
    });

    $("incident-filter").addEventListener("change", renderIncidentList);

    $("disposition-form").addEventListener("submit", async (e) => {
      e.preventDefault();
      const cand = selectedCandidate();
      if (!cand) return;
      try {
        await fetchJSON(`/v1/review-cases/${encodeURIComponent(cand.case_id)}/dispositions`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            reviewer_id: $("disp-reviewer").value.trim() || "sandbox-reviewer",
            disposition: $("disp-value").value,
            notes: $("disp-notes").value.trim(),
          }),
        });
        $("disp-notes").value = "";
        const updated = await fetchJSON("/api/sandbox/dispositions");
        state.data.dispositions = updated.dispositions || [];
        state.data.cases = updated.cases || [];
        renderCandidateQueue();
        renderCaseHeader(cand);
        renderDispositions(cand);
        showToast(`Recorded disposition for ${cand.player_id}`);
      } catch (err) {
        showToast(err.message);
      }
    });

    $("timeline-session").addEventListener("change", () => loadTimeline($("timeline-session").value));
    $("timeline-type").addEventListener("change", renderTimelineEntries);
    $("timeline-search").addEventListener("input", renderTimelineEntries);
    $("timeline-related").addEventListener("change", renderTimelineEntries);
  }

  function switchTab(name) {
    state.activeTab = name;
    document.querySelectorAll(".tab").forEach((el) => {
      el.classList.toggle("active", el.dataset.tab === name);
    });
    ["evidence", "stats", "timeline"].forEach((key) => {
      $(`tab-${key}`).classList.toggle("hidden", key !== name);
    });
    if (name === "evidence") {
      requestAnimationFrame(() => window.SandboxCanvas?.render());
    }
    if (name === "timeline") {
      const sel = $("timeline-session").value;
      if (sel) loadTimeline(sel);
    }
  }

  function applyState(data) {
    state.data = data;
    const scenarioSelect = $("cfg-scenario");
    scenarioSelect.replaceChildren(
      ...(data.scenarios || []).map((sc) => new Option(sc.label, sc.id))
    );
    scenarioSelect.value = data.config.scenario;
    $("cfg-seed").value = data.config.seed;
    $("cfg-sessions").value = data.config.sessions_per_player;
    $("cfg-trials").value = data.config.trials_per_session;
    $("run-meta").textContent = `${data.algorithm_run.run_id} · ${data.config.map_id} · seed ${data.config.seed}`;

    renderQuality(data.data_quality);
    renderCandidateQueue();

    const first = (data.candidates || [])[0];
    if (first && !state.selectedPlayerID) {
      selectCandidate(first.player_id);
    } else if (state.selectedPlayerID) {
      selectCandidate(state.selectedPlayerID);
    }
  }

  function renderQuality(q) {
    const items = [
      ["Batches", q.batch_count],
      ["Events", q.event_count],
      ["Strong Hidden", q.strong_hidden_observation_count],
      ["Neutral Ctrl", q.neutral_control_observation_count],
      ["Gunshot Cues", q.gunshot_cue_count],
      ["Footstep Cues", q.footstep_cue_count],
    ];
    const grid = $("quality-grid");
    grid.replaceChildren();
    for (const [label, value] of items) {
      const div = document.createElement("div");
      div.className = "q-item";
      const s = document.createElement("span");
      s.textContent = label;
      const st = document.createElement("strong");
      st.textContent = value;
      div.append(s, st);
      grid.append(div);
    }
  }

  function caseStatus(caseID) {
    const found = (state.data?.cases || []).find((c) => c.case_id === caseID);
    return found?.status || "OPEN";
  }

  function renderCandidateQueue() {
    const list = $("candidate-list");
    list.replaceChildren();
    const search = $("queue-search").value.trim().toLowerCase();
    const candidates = (state.data?.candidates || []).filter((c) => {
      if (state.tierFilter && c.review_priority.tier !== state.tierFilter) return false;
      if (search && !(c.player_id + " " + c.archetype + " " + c.archetype_summary).toLowerCase().includes(search)) return false;
      return true;
    });
    $("queue-count").textContent = `${candidates.length} candidate${candidates.length === 1 ? "" : "s"}`;

    for (const cand of candidates) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "cand-card" + (cand.player_id === state.selectedPlayerID ? " active" : "");

      const top = document.createElement("div");
      top.className = "cand-card-top";
      const title = document.createElement("strong");
      title.textContent = cand.player_id;
      const badge = document.createElement("span");
      badge.className = `mini-tier tier-${cand.review_priority.tier}`;
      badge.textContent = cand.review_priority.tier.replaceAll("_", " ");
      top.append(title, badge);

      const arch = document.createElement("div");
      arch.className = "cand-card-arch";
      arch.textContent = `${cand.archetype.replaceAll("_", " ")} · ${caseStatus(cand.case_id)}`;

      const meta = document.createElement("div");
      meta.className = "cand-card-meta";
      const liftSpan = document.createElement("span");
      liftSpan.textContent = `Lift ${fmtSigned(cand.readiness.readiness_lift)} (LB ${fmtSigned(cand.readiness.readiness_lift_lower_bound)})`;
      const countsSpan = document.createElement("span");
      countsSpan.textContent = `${cand.readiness.hidden_trials}H / ${cand.readiness.control_trials}N`;
      meta.append(liftSpan, countsSpan);

      btn.append(top, arch, meta);
      btn.addEventListener("click", () => selectCandidate(cand.player_id));
      list.append(btn);
    }

    if (!candidates.length) {
      const p = document.createElement("p");
      p.className = "muted small";
      p.textContent = "No candidates match this filter.";
      list.append(p);
    }
  }

  function selectedCandidate() {
    return (state.data?.candidates || []).find((c) => c.player_id === state.selectedPlayerID) || null;
  }

  function selectCandidate(playerID) {
    state.selectedPlayerID = playerID;
    state.selectedIncidentID = "";
    renderCandidateQueue();
    const cand = selectedCandidate();
    if (!cand) return;

    renderCaseHeader(cand);
    renderKPIs(cand);
    renderIncidentList();
    renderStatsTab(cand);
    renderDispositions(cand);
    populateSessionSelect(cand);
  }

  function renderCaseHeader(cand) {
    $("player-title").textContent = cand.player_id;
    $("case-id-tag").textContent = `${cand.case_id} · ${cand.candidate_id}`;
    $("archetype-summary").textContent = cand.archetype_summary;

    const tierEl = $("tier-badge");
    tierEl.className = `tier-badge tier-${cand.review_priority.tier}`;
    tierEl.textContent = cand.review_priority.tier.replaceAll("_", " ");

    $("case-status-badge").textContent = `CASE: ${caseStatus(cand.case_id)}`;

    const strip = $("reason-strip");
    strip.replaceChildren();
    for (const reason of cand.review_priority.reasons || []) {
      const pill = document.createElement("span");
      const isWarn = reason.includes("suppressed") || reason.includes("insufficient");
      pill.className = "reason-pill" + (isWarn ? " warn" : "");
      pill.textContent = reason;
      strip.append(pill);
    }
  }

  function renderKPIs(cand) {
    const r = cand.readiness;
    $("kpi-lift").textContent = `${fmtSigned(r.readiness_lift)} (LB ${fmtSigned(r.readiness_lift_lower_bound)})`;
    $("kpi-lift-sub").textContent = `Hidden ${fmtPct(r.hidden_posterior_mean)} (${r.hidden_successes}/${r.hidden_trials}) vs Neutral ${fmtPct(r.control_posterior_mean)} (${r.control_successes}/${r.control_trials})`;

    $("kpi-breadth").textContent = `${r.independent_session_count} / ${r.independent_encounter_count} / ${r.independent_target_count}`;
    $("kpi-breadth-sub").textContent = `Gates: ≥3 ses, ≥5 enc, ≥5 tgt, ≥20 hidden`;

    const m = cand.matched_model;
    if (m.converged && !m.separated) {
      $("kpi-logit").textContent = `OR ${m.odds_ratio.toFixed(2)}`;
      $("kpi-logit-sub").textContent = `95% CI [${m.lower_95.toFixed(2)}, ${m.upper_95.toFixed(2)}] · ${m.useful_strata} strata`;
    } else {
      $("kpi-logit").textContent = m.separated ? "Separated" : "Unconverged";
      $("kpi-logit-sub").textContent = `${m.useful_strata} useful strata (${m.observation_count} obs)`;
    }

    const s = cand.stability;
    $("kpi-loso").textContent = s.direction_stable ? "Direction Stable" : "Not Stable";
    $("kpi-loso-sub").textContent = `${s.session_count} sessions · lift [${fmtSigned(s.minimum_lift)}, ${fmtSigned(s.maximum_lift)}]`;

    const sec = cand.sector_selection;
    if (sec.sample_count > 0) {
      $("kpi-sector").textContent = `C=${sec.observed_concentration.toFixed(2)} (p=${sec.permutation_p_value.toFixed(3)})`;
      $("kpi-sector-sub").textContent = `Null mean ${sec.null_mean.toFixed(2)} · n=${sec.sample_count} turns`;
    } else {
      $("kpi-sector").textContent = "No turn pairs";
      $("kpi-sector-sub").textContent = "No camera-turn enrichment pairs";
    }

    const pre = cand.pre_exposure;
    if (pre.incident_count > 0) {
      $("kpi-pre").textContent = `${fmtPct(pre.pre_exposure_rate_lower)}–${fmtPct(pre.pre_exposure_rate_upper)}`;
      $("kpi-pre-sub").textContent = `${pre.definite_pre_exposure_count} def / ${pre.ambiguous_timing_count} ambig (n=${pre.incident_count}) · non-promoting`;
    } else {
      $("kpi-pre").textContent = "No intervals";
      $("kpi-pre-sub").textContent = "Experimental supporting only";
    }
  }

  function renderIncidentList() {
    const cand = selectedCandidate();
    const list = $("incident-list");
    list.replaceChildren();
    if (!cand) return;

    const filter = $("incident-filter").value;
    const items = (state.data?.incidents || []).filter((inc) => {
      if (inc.player_id !== cand.player_id) return false;
      if (filter === "hidden_unexplained") return inc.strong_hidden_eligible && inc.cue_class === "UNEXPLAINED_IN_CAPTURED_DATA";
      if (filter === "hidden_audio") return inc.strong_hidden_eligible && inc.cue_class !== "UNEXPLAINED_IN_CAPTURED_DATA";
      if (filter === "neutral") return inc.control_eligible;
      return true;
    });

    $("incident-count").textContent = `${items.length} observation${items.length === 1 ? "" : "s"}`;

    for (const inc of items) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "inc-item" + (inc.incident_id === state.selectedIncidentID ? " active" : "");

      const top = document.createElement("div");
      top.className = "inc-top";
      const left = document.createElement("strong");
      left.textContent = inc.visibility_class.replaceAll("_", " ");
      const right = document.createElement("span");
      right.className = "tag " + (inc.outcome_observed ? "tag-ready" : "tag-calm");
      right.textContent = inc.outcome_observed ? "READINESS" : "NO TRANSITION";
      top.append(left, right);

      const sub = document.createElement("div");
      sub.className = "inc-sub";
      const targetPart = inc.target_player_id ? `vs ${inc.target_player_id}` : "neutral no-target";
      const cueTag = inc.cue_class === "UNEXPLAINED_IN_CAPTURED_DATA" ? "Unexplained" : inc.cue_class;
      const blockerPart = inc.blocker_type ? ` · ${inc.blocker_type}` : "";
      sub.textContent = `${fmtTime(inc.started_ms)} · ${targetPart} · ${cueTag}${blockerPart}`;

      btn.append(top, sub);
      btn.addEventListener("click", () => selectIncident(inc.incident_id));
      list.append(btn);
    }

    if (items.length) {
      const exists = items.some((i) => i.incident_id === state.selectedIncidentID);
      if (!exists) {
        const preferred =
          items.find((i) => i.strong_hidden_eligible && i.outcome_observed) ||
          items.find((i) => i.strong_hidden_eligible) ||
          items[0];
        selectIncident(preferred.incident_id);
      }
    } else {
      window.SandboxCanvas?.setIncident(null);
      $("canvas-status").textContent = "No observations match the active filter";
      $("event-context-body").textContent = "No incident selected.";
      $("ray-cue-body").textContent = "No incident selected.";
      $("timing-controls-body").textContent = "No incident selected.";
    }
  }

  async function selectIncident(id) {
    state.selectedIncidentID = id;
    renderIncidentListSelection();
    try {
      const detail = await fetchJSON(`/api/sandbox/incidents/${encodeURIComponent(id)}`);
      state.selectedIncidentDetail = detail;
      const s = detail.summary;
      $("canvas-status").textContent = `${s.visibility_class} · ${s.target_player_id ? "target " + s.target_player_id : "neutral control"} · cell ${s.area_cell} · ${s.distance_band}m`;
      window.SandboxCanvas?.setIncident(detail);
      renderEventContext(detail);
      renderRayAndCues(detail);
      renderTimingAndControls(detail);
    } catch (err) {
      showToast(err.message);
    }
  }

  function renderIncidentListSelection() {
    const items = $("incident-list").querySelectorAll(".inc-item");
    const cand = selectedCandidate();
    if (!cand) return;
    // Re-sync active styling by re-running a lightweight pass using stored summary list
    const filter = $("incident-filter").value;
    const filtered = (state.data?.incidents || []).filter((inc) => {
      if (inc.player_id !== cand.player_id) return false;
      if (filter === "hidden_unexplained") return inc.strong_hidden_eligible && inc.cue_class === "UNEXPLAINED_IN_CAPTURED_DATA";
      if (filter === "hidden_audio") return inc.strong_hidden_eligible && inc.cue_class !== "UNEXPLAINED_IN_CAPTURED_DATA";
      if (filter === "neutral") return inc.control_eligible;
      return true;
    });
    items.forEach((el, idx) => {
      el.classList.toggle("active", filtered[idx]?.incident_id === state.selectedIncidentID);
    });
  }

  function makeKVTable(rows) {
    const table = document.createElement("table");
    table.className = "kv-table";
    const tbody = document.createElement("tbody");
    for (const [k, v] of rows) {
      const tr = document.createElement("tr");
      const th = document.createElement("th");
      th.textContent = k;
      const td = document.createElement("td");
      td.className = "mono";
      td.textContent = v;
      tr.append(th, td);
      tbody.append(tr);
    }
    table.append(tbody);
    return table;
  }

  function renderEventContext(detail) {
    const root = $("event-context-body");
    root.replaceChildren();
    const ctx = detail.event_context;
    if (!ctx) {
      root.textContent = "Event context v1 disabled in replay config.";
      return;
    }
    const obs = ctx.observer;
    const rows = [
      ["Contract Version", `${ctx.version} (captured ${fmtTime(ctx.captured_ms)})`],
      ["Observer", `${obs.player_id} · ${obs.movement_state} (${obs.movement_speed_mps} m/s)`],
      ["Observer Pos", `${obs.position.x}, ${obs.position.y}, ${obs.position.z}`],
      ["Item / Raised", `${obs.item_in_hands_type_id || "none"} · raised=${obs.weapon_raised}`],
    ];
    if (ctx.target) {
      rows.push(
        ["Target", `${ctx.target.player_id} · ${ctx.target.movement_state} (${ctx.target.movement_speed_mps} m/s)`],
        ["Target Pos", `${ctx.target.position.x}, ${ctx.target.position.y}, ${ctx.target.position.z}`],
        ["Target Item", ctx.target.item_in_hands_type_id || "none"]
      );
    } else {
      rows.push(["Target", "Omitted (neutral no-relevant-target opportunity)"]);
    }
    if (detail.occlusion_start_event_context) {
      rows.push(["Sustained Probe", `Initial snapshot retained at ${fmtTime(detail.occlusion_start_event_context.captured_ms)}`]);
    }
    root.append(makeKVTable(rows));
  }

  function renderRayAndCues(detail) {
    const root = $("ray-cue-body");
    root.replaceChildren();
    const rays = detail.visibility_ray_evidence?.points || [];
    if (rays.length) {
      const rows = rays.map((pt) => [
        pt.point_name,
        `${pt.result} · ${pt.contact_distance_metres}m · ${pt.blocker_type || pt.contact_object_type || "clear"}`,
      ]);
      root.append(makeKVTable(rows));
    } else {
      const p = document.createElement("p");
      p.className = "muted small";
      p.textContent = "Neutral control opportunity — no target visibility rays required.";
      root.append(p);
    }

    const cues = detail.review_incident?.cue_facts || [];
    const cueHead = document.createElement("p");
    cueHead.className = "eyebrow";
    cueHead.style.marginTop = "12px";
    cueHead.textContent = `AUDIO / VISUAL CUE FACTS (${cues.length})`;
    root.append(cueHead);

    if (!cues.length) {
      const p = document.createElement("p");
      p.className = "muted small";
      p.textContent = `Cue class: ${detail.summary.cue_class} (no qualifying prior cue captured).`;
      root.append(p);
    } else {
      const cueRows = cues.map((c) => [
        c.cue_type.replaceAll("_", " "),
        `${c.details?.audibility || c.details?.raw || "captured"} · ${c.details?.distance_metres ? c.details.distance_metres + "m" : fmtTime(c.occurred_ms)}`,
      ]);
      root.append(makeKVTable(cueRows));
    }
  }

  function renderTimingAndControls(detail) {
    const root = $("timing-controls-body");
    root.replaceChildren();
    const t = detail.review_incident?.timing_uncertainty || {};
    const rows = [
      ["Decision Window", `${fmtTime(t.started_ms)} → ${fmtTime(t.closed_ms)} (5s)`],
      ["Queue Delay", `${t.queue_delay_ms ?? 0} ms`],
      ["Readiness Outcome", t.outcome_observed ? `Observed (${fmtTime(t.outcome_lower_ms)}..${fmtTime(t.outcome_upper_ms)} ±${t.outcome_uncertainty_ms}ms)` : "None within window"],
      ["Occlusion Duration", detail.summary.occlusion_duration_ms ? `${detail.summary.occlusion_duration_ms} ms` : "N/A"],
      ["Matched Neutrals", `${(detail.review_incident?.matched_controls || []).length} controls in exact stratum`],
    ];
    if (t.first_exposure_lower) {
      rows.push(["First Exposure", `${fmtTime(t.first_exposure_lower)}..${fmtTime(t.first_exposure_upper)} (experimental)`]);
    }
    root.append(makeKVTable(rows));
  }

  function renderStatsTab(cand) {
    const bars = $("readiness-bars");
    bars.replaceChildren();
    const r = cand.readiness;
    const barSpecs = [
      ["Hidden Unexplained Posterior Rate", r.hidden_posterior_mean, "bar-hidden"],
      ["Neutral Control Posterior Rate", r.control_posterior_mean, "bar-neutral"],
      ["Readiness Lift Lower Bound (95%)", Math.max(0, r.readiness_lift_lower_bound), "bar-lift"],
    ];
    for (const [label, value, cls] of barSpecs) {
      const wrap = document.createElement("div");
      wrap.className = "bar-row";
      const lbl = document.createElement("label");
      const left = document.createElement("span");
      left.textContent = label;
      const right = document.createElement("strong");
      right.className = "mono";
      right.textContent = fmtPct(value);
      lbl.append(left, right);
      const track = document.createElement("div");
      track.className = "bar-track";
      const fill = document.createElement("div");
      fill.className = `bar-fill ${cls}`;
      fill.style.width = `${Math.max(2, Math.min(100, value * 100)).toFixed(1)}%`;
      track.append(fill);
      wrap.append(lbl, track);
      bars.append(wrap);
    }

    const tbody = $("neg-controls-body");
    tbody.replaceChildren();
    for (const chk of state.data?.negative_controls?.checks || []) {
      const tr = document.createElement("tr");
      const tdName = document.createElement("td");
      tdName.textContent = chk.name;
      const tdStatus = document.createElement("td");
      const pill = document.createElement("span");
      if (!chk.available) {
        pill.className = "tag tag-unexp";
        pill.textContent = "UNAVAILABLE (FAIL-CLOSED)";
      } else if (chk.passed) {
        pill.className = "tag tag-cue";
        pill.textContent = "PASSED";
      } else {
        pill.className = "tag tag-ready";
        pill.textContent = "FAILED";
      }
      tdStatus.append(pill);
      const tdEffect = document.createElement("td");
      tdEffect.className = "mono";
      tdEffect.textContent = chk.available ? chk.effect.toFixed(3) : "—";
      const tdReason = document.createElement("td");
      tdReason.className = "muted";
      tdReason.textContent = chk.reason || "Within materiality limit (< 0.05)";
      tr.append(tdName, tdStatus, tdEffect, tdReason);
      tbody.append(tr);
    }

    const versions = $("algo-versions");
    versions.replaceChildren();
    const map = state.data?.algorithm_run?.algorithm_versions || {};
    for (const [k, v] of Object.entries(map).sort()) {
      const chip = document.createElement("div");
      chip.className = "version-chip";
      const s = document.createElement("span");
      s.textContent = k;
      const m = document.createElement("strong");
      m.className = "mono";
      m.textContent = v;
      chip.append(s, m);
      versions.append(chip);
    }

    const lim = $("limitations-list");
    lim.replaceChildren();
    for (const text of state.data?.data_quality?.limitations || []) {
      const li = document.createElement("li");
      li.textContent = text;
      lim.append(li);
    }
  }

  function renderDispositions(cand) {
    const root = $("disposition-list");
    root.replaceChildren();
    const list = (state.data?.dispositions || []).filter((d) => d.case_id === cand.case_id).reverse();
    if (!list.length) {
      root.textContent = "No dispositions recorded for this case yet.";
      return;
    }
    for (const item of list) {
      const card = document.createElement("div");
      card.className = "audit-entry";
      const head = document.createElement("div");
      head.style.display = "flex";
      head.style.justifyContent = "space-between";
      const strong = document.createElement("strong");
      strong.textContent = item.disposition;
      const who = document.createElement("span");
      who.className = "mono muted small";
      who.textContent = `${item.reviewer_id} · ${new Date(item.created_at).toLocaleTimeString()}`;
      head.append(strong, who);
      const notes = document.createElement("div");
      notes.className = "muted small";
      notes.style.marginTop = "4px";
      notes.textContent = item.notes || "(no reviewer notes)";
      card.append(head, notes);
      root.append(card);
    }
  }

  function populateSessionSelect(cand) {
    const sel = $("timeline-session");
    sel.replaceChildren(...(cand.player_sessions || []).map((sid) => new Option(sid, sid)));
    if (state.activeTab === "timeline" && sel.value) {
      loadTimeline(sel.value);
    }
  }

  async function loadTimeline(sessionID) {
    if (!sessionID) return;
    try {
      const data = await fetchJSON(`/v1/explore/timeline?player_session_id=${encodeURIComponent(sessionID)}&limit=1500`);
      state.timeline = data;
      const types = [...new Set((data.entries || []).map((e) => e.event_type))].sort();
      const filter = $("timeline-type");
      const current = filter.value;
      filter.replaceChildren(new Option("All events", ""), ...types.map((t) => new Option(t.replaceAll("_", " "), t)));
      filter.value = types.includes(current) ? current : "";
      renderTimelineEntries();
    } catch (err) {
      showToast(err.message);
    }
  }

  function renderTimelineEntries() {
    const root = $("timeline-list");
    root.replaceChildren();
    if (!state.timeline) return;
    const type = $("timeline-type").value;
    const search = $("timeline-search").value.trim().toLowerCase();
    const includeRelated = $("timeline-related").checked;
    const selectedSession = state.timeline.session.player_session_id;

    let count = 0;
    for (const ev of state.timeline.entries || []) {
      if (type && ev.event_type !== type) continue;
      if (!includeRelated && ev.player_session_id !== selectedSession) continue;
      if (search && !JSON.stringify(ev).toLowerCase().includes(search)) continue;
      count++;

      const details = document.createElement("details");
      details.className = "tl-item";
      const summary = document.createElement("summary");
      const time = document.createElement("span");
      time.className = "mono muted small";
      time.textContent = fmtTime(ev.server_time_ms);
      const title = document.createElement("span");
      const st = document.createElement("strong");
      st.textContent = ev.event_type.replaceAll("_", " ");
      const sub = document.createElement("span");
      sub.className = "muted small";
      sub.textContent = " · " + ev.summary;
      title.append(st, sub);
      const badge = document.createElement("span");
      badge.className = "tag " + (ev.authority === "A" ? "tag-cue" : "tag-unexp");
      badge.textContent = `TIER ${ev.authority || "?"}`;
      summary.append(time, title, badge);

      const pre = document.createElement("pre");
      pre.textContent = JSON.stringify(ev.payload, null, 2);
      details.append(summary, pre);
      root.append(details);
    }
    if (!count) {
      const p = document.createElement("p");
      p.className = "muted small";
      p.textContent = "No timeline events match these filters.";
      root.append(p);
    }
  }

  boot();
})();
