window.SandboxCanvas = (() => {
  const state = {
    incident: null,
    phase: "final",
    frameIndex: 0,
    zoom: 1,
    panX: 0,
    panZ: 0,
    playing: false,
    timer: null,
    dragging: false,
    lastMouseX: 0,
    lastMouseY: 0,
  };

  const $ = (id) => document.getElementById(id);
  let canvas, ctx;

  function init() {
    canvas = $("tactical-canvas");
    if (!canvas) return;
    ctx = canvas.getContext("2d");

    $("phase-final").addEventListener("click", () => setPhase("final"));
    $("phase-start").addEventListener("click", () => setPhase("start"));
    $("canvas-fit").addEventListener("click", () => {
      state.zoom = 1;
      state.panX = 0;
      state.panZ = 0;
      render();
    });
    $("canvas-in").addEventListener("click", () => {
      state.zoom = Math.min(6, state.zoom * 1.35);
      render();
    });
    $("canvas-out").addEventListener("click", () => {
      state.zoom = Math.max(0.35, state.zoom / 1.35);
      render();
    });
    $("play-toggle").addEventListener("click", togglePlay);
    $("frame-prev").addEventListener("click", () => stepFrame(-1));
    $("frame-next").addEventListener("click", () => stepFrame(1));
    $("frame-slider").addEventListener("input", (e) => {
      stopPlay();
      state.frameIndex = Number(e.target.value) || 0;
      updateFrameLabel();
      render();
    });

    canvas.addEventListener("mousedown", (e) => {
      state.dragging = true;
      state.lastMouseX = e.clientX;
      state.lastMouseY = e.clientY;
    });
    window.addEventListener("mouseup", () => {
      state.dragging = false;
    });
    window.addEventListener("mousemove", (e) => {
      if (!state.dragging) return;
      const dx = e.clientX - state.lastMouseX;
      const dy = e.clientY - state.lastMouseY;
      state.lastMouseX = e.clientX;
      state.lastMouseY = e.clientY;
      state.panX += dx;
      state.panZ += dy;
      render();
    });

    new ResizeObserver(render).observe(canvas);
  }

  function setIncident(detail) {
    stopPlay();
    state.incident = detail;
    state.phase = "final";
    state.zoom = 1;
    state.panX = 0;
    state.panZ = 0;

    const frames = detail?.replay_frames || [];
    state.frameIndex = Math.max(0, frames.length - 1);
    const slider = $("frame-slider");
    slider.min = 0;
    slider.max = Math.max(0, frames.length - 1);
    slider.value = state.frameIndex;

    const hasStart = Boolean(detail?.occlusion_start_ray_evidence || detail?.occlusion_start_event_context);
    $("phase-start").disabled = !hasStart;
    updatePhaseButtons();
    updateFrameLabel();
    render();
  }

  function setPhase(phase) {
    state.phase = phase;
    updatePhaseButtons();
    render();
  }

  function updatePhaseButtons() {
    $("phase-final").classList.toggle("active", state.phase === "final");
    $("phase-start").classList.toggle("active", state.phase === "start");
  }

  function togglePlay() {
    const frames = state.incident?.replay_frames || [];
    if (frames.length < 2) return;
    if (state.playing) {
      stopPlay();
      return;
    }
    if (state.frameIndex >= frames.length - 1) {
      state.frameIndex = 0;
    }
    state.playing = true;
    $("play-toggle").textContent = "❚❚ Pause";
    state.timer = setInterval(() => {
      const total = (state.incident?.replay_frames || []).length;
      if (state.frameIndex >= total - 1) {
        stopPlay();
        return;
      }
      state.frameIndex++;
      $("frame-slider").value = state.frameIndex;
      updateFrameLabel();
      render();
    }, 900);
  }

  function stopPlay() {
    state.playing = false;
    if (state.timer) {
      clearInterval(state.timer);
      state.timer = null;
    }
    const btn = $("play-toggle");
    if (btn) btn.textContent = "▶ Play";
  }

  function stepFrame(delta) {
    stopPlay();
    const frames = state.incident?.replay_frames || [];
    if (!frames.length) return;
    state.frameIndex = Math.max(0, Math.min(frames.length - 1, state.frameIndex + delta));
    $("frame-slider").value = state.frameIndex;
    updateFrameLabel();
    render();
  }

  function updateFrameLabel() {
    const frames = state.incident?.replay_frames || [];
    const label = $("frame-label");
    if (!frames.length) {
      label.textContent = "No replay frames";
      return;
    }
    const frame = frames[state.frameIndex] || frames[0];
    const relMS = frame.time_ms - (state.incident?.summary?.started_ms || frame.time_ms);
    const sign = relMS >= 0 ? "+" : "";
    label.textContent = `Frame ${state.frameIndex + 1}/${frames.length} · ${sign}${relMS}ms · ${frame.event_type}`;
  }

  function collectPoints(detail, raySet, ctxSnap, frames) {
    const pts = [];
    if (ctxSnap?.observer?.position) pts.push(ctxSnap.observer.position);
    if (ctxSnap?.target?.position) pts.push(ctxSnap.target.position);
    for (const r of raySet?.points || []) {
      pts.push(r.ray_origin, r.ray_destination);
      if (r.contact_present) pts.push(r.contact_position);
    }
    for (const f of frames || []) {
      pts.push(f.observer_position);
      if (f.target_position) pts.push(f.target_position);
    }
    for (const a of detail?.audio_overlays || []) {
      pts.push(a.source_position);
    }
    return pts.filter((p) => p && Number.isFinite(p.x) && Number.isFinite(p.z));
  }

  function render() {
    if (!canvas || !ctx || !canvas.clientWidth) return;
    const dpr = window.devicePixelRatio || 1;
    const w = canvas.clientWidth;
    const h = canvas.clientHeight;
    if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
      canvas.width = Math.round(w * dpr);
      canvas.height = Math.round(h * dpr);
    }
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.textAlign = "left";
    ctx.textBaseline = "alphabetic";
    ctx.fillStyle = "#0b0f0d";
    ctx.fillRect(0, 0, w, h);

    const detail = state.incident;
    if (!detail) {
      ctx.fillStyle = "#6e7c72";
      ctx.font = "13px Inter, system-ui, sans-serif";
      ctx.textAlign = "center";
      ctx.fillText("Select an incident to render 2D spatial geometry and visibility rays", w / 2, h / 2);
      return;
    }

    const useStart = state.phase === "start" && (detail.occlusion_start_ray_evidence || detail.occlusion_start_event_context);
    const raySet = useStart ? detail.occlusion_start_ray_evidence : detail.visibility_ray_evidence;
    const ctxSnap = useStart ? detail.occlusion_start_event_context : detail.event_context;
    const frames = detail.replay_frames || [];
    const activeFrame = frames[state.frameIndex] || null;

    const pts = collectPoints(detail, raySet, ctxSnap, frames);
    if (!pts.length) {
      ctx.fillStyle = "#6e7c72";
      ctx.font = "13px Inter, system-ui, sans-serif";
      ctx.textAlign = "center";
      ctx.fillText("No spatial coordinates attached to this observation", w / 2, h / 2);
      return;
    }

    let minX = Infinity, maxX = -Infinity, minZ = Infinity, maxZ = -Infinity;
    for (const p of pts) {
      if (p.x < minX) minX = p.x;
      if (p.x > maxX) maxX = p.x;
      if (p.z < minZ) minZ = p.z;
      if (p.z > maxZ) maxZ = p.z;
    }
    const centerX = (minX + maxX) / 2;
    const centerZ = (minZ + maxZ) / 2;
    const spanX = Math.max(36, (maxX - minX) * 1.45 + 16);
    const spanZ = Math.max(36, (maxZ - minZ) * 1.45 + 16);
    const baseScale = Math.min((w - 80) / spanX, (h - 70) / spanZ);
    const scale = baseScale * state.zoom;

    const toScreen = (p) => ({
      x: w / 2 + (p.x - centerX) * scale + state.panX,
      y: h / 2 - (p.z - centerZ) * scale + state.panZ,
    });

    // Draw metric grid (10m minor, 100m area cell major)
    const gridStep = scale > 6 ? 10 : scale > 2 ? 25 : 50;
    const worldLeft = centerX - (w / 2 + state.panX) / scale;
    const worldRight = centerX + (w / 2 - state.panX) / scale;
    const worldBottom = centerZ - (h / 2 - state.panZ) / scale;
    const worldTop = centerZ + (h / 2 + state.panZ) / scale;

    ctx.lineWidth = 1;
    for (let gx = Math.floor(worldLeft / gridStep) * gridStep; gx <= worldRight; gx += gridStep) {
      const s = toScreen({ x: gx, z: centerZ });
      const major = Math.abs(gx % 100) < 0.01;
      ctx.strokeStyle = major ? "#26332a" : "#151c17";
      ctx.beginPath();
      ctx.moveTo(s.x, 0);
      ctx.lineTo(s.x, h);
      ctx.stroke();
      if (major || gridStep >= 25) {
        ctx.fillStyle = "#526357";
        ctx.font = "10px ui-monospace, monospace";
        ctx.fillText(`X:${gx}`, s.x + 3, 13);
      }
    }
    for (let gz = Math.floor(worldBottom / gridStep) * gridStep; gz <= worldTop; gz += gridStep) {
      const s = toScreen({ x: centerX, z: gz });
      const major = Math.abs(gz % 100) < 0.01;
      ctx.strokeStyle = major ? "#26332a" : "#151c17";
      ctx.beginPath();
      ctx.moveTo(0, s.y);
      ctx.lineTo(w, s.y);
      ctx.stroke();
      if (major || gridStep >= 25) {
        ctx.fillStyle = "#526357";
        ctx.font = "10px ui-monospace, monospace";
        ctx.fillText(`Z:${gz}`, 6, s.y - 3);
      }
    }

    // Draw audio cue ranges
    for (const audio of detail.audio_overlays || []) {
      const sp = toScreen(audio.source_position);
      const radiusPx = Math.min(Math.max(18, audio.likely_range_metres * scale), 260);
      ctx.save();
      ctx.beginPath();
      ctx.arc(sp.x, sp.y, radiusPx, 0, Math.PI * 2);
      ctx.fillStyle = "rgba(240, 200, 104, 0.07)";
      ctx.fill();
      ctx.setLineDash([5, 4]);
      ctx.strokeStyle = "rgba(240, 200, 104, 0.65)";
      ctx.lineWidth = 1.4;
      ctx.stroke();
      ctx.restore();

      ctx.fillStyle = "#f0c868";
      ctx.font = "600 10.5px Inter, system-ui, sans-serif";
      ctx.fillText(`🔊 ${audio.summary}`, sp.x + 8, sp.y - 10);
    }

    // Draw observer frame trajectory
    if (frames.length > 1) {
      ctx.strokeStyle = "rgba(184, 243, 107, 0.35)";
      ctx.lineWidth = 2;
      ctx.beginPath();
      frames.forEach((f, idx) => {
        const sp = toScreen(f.observer_position);
        if (idx === 0) ctx.moveTo(sp.x, sp.y);
        else ctx.lineTo(sp.x, sp.y);
      });
      ctx.stroke();
    }

    // Draw 5-point visibility rays
    let blockerLabelDrawn = false;
    for (const ray of raySet?.points || []) {
      const origin = toScreen(ray.ray_origin);
      const dest = toScreen(ray.ray_destination);
      const contact = ray.contact_present ? toScreen(ray.contact_position) : dest;
      const blocked = ray.result === "HARD_BLOCKED";
      const ambig = ray.result === "AMBIGUOUS";

      // Dashed faint continuation behind blocker
      if (blocked && ray.contact_present) {
        ctx.save();
        ctx.setLineDash([4, 4]);
        ctx.strokeStyle = "rgba(239, 131, 123, 0.28)";
        ctx.lineWidth = 1.2;
        ctx.beginPath();
        ctx.moveTo(contact.x, contact.y);
        ctx.lineTo(dest.x, dest.y);
        ctx.stroke();
        ctx.restore();
      }

      ctx.strokeStyle = blocked ? "#ef837b" : ambig ? "#f0c868" : "#6ee7b7";
      ctx.lineWidth = ray.point_name === "HEAD" ? 2.2 : 1.3;
      ctx.beginPath();
      ctx.moveTo(origin.x, origin.y);
      ctx.lineTo(contact.x, contact.y);
      ctx.stroke();

      if (blocked && ray.contact_present) {
        ctx.strokeStyle = "#ef837b";
        ctx.lineWidth = 2;
        ctx.beginPath();
        ctx.moveTo(contact.x - 4, contact.y - 4);
        ctx.lineTo(contact.x + 4, contact.y + 4);
        ctx.moveTo(contact.x + 4, contact.y - 4);
        ctx.lineTo(contact.x - 4, contact.y + 4);
        ctx.stroke();

        if (!blockerLabelDrawn && ray.blocker_type) {
          blockerLabelDrawn = true;
          ctx.fillStyle = "rgba(38, 20, 20, 0.9)";
          const label = `Blocker: ${ray.blocker_type} (${ray.contact_distance_metres}m)`;
          ctx.font = "600 10.5px ui-monospace, monospace";
          const tw = ctx.measureText(label).width;
          ctx.fillRect(contact.x - tw / 2 - 6, contact.y - 24, tw + 12, 18);
          ctx.strokeStyle = "rgba(239, 131, 123, 0.65)";
          ctx.lineWidth = 1;
          ctx.strokeRect(contact.x - tw / 2 - 6, contact.y - 24, tw + 12, 18);
          ctx.fillStyle = "#ffb4ae";
          ctx.fillText(label, contact.x - tw / 2, contact.y - 11);
        }
      }
    }

    // Observer marker + facing cone
    const obsPos = activeFrame?.observer_position || ctxSnap?.observer?.position;
    const obsYaw = activeFrame ? activeFrame.observer_yaw_deg : (ctxSnap?.observer?.orientation?.x || 0);
    const weaponRaised = activeFrame ? activeFrame.weapon_raised : Boolean(ctxSnap?.observer?.weapon_raised);
    if (obsPos) {
      const sp = toScreen(obsPos);
      const yawRad = (obsYaw * Math.PI) / 180;
      const coneLen = 38;
      const spread = (24 * Math.PI) / 180;
      ctx.beginPath();
      ctx.moveTo(sp.x, sp.y);
      ctx.lineTo(sp.x + Math.sin(yawRad - spread) * coneLen, sp.y - Math.cos(yawRad - spread) * coneLen);
      ctx.lineTo(sp.x + Math.sin(yawRad + spread) * coneLen, sp.y - Math.cos(yawRad + spread) * coneLen);
      ctx.closePath();
      ctx.fillStyle = weaponRaised ? "rgba(239, 131, 123, 0.22)" : "rgba(184, 243, 107, 0.16)";
      ctx.fill();

      if (weaponRaised) {
        ctx.beginPath();
        ctx.arc(sp.x, sp.y, 13, 0, Math.PI * 2);
        ctx.strokeStyle = "rgba(239, 131, 123, 0.85)";
        ctx.lineWidth = 2;
        ctx.stroke();
      }
      ctx.beginPath();
      ctx.arc(sp.x, sp.y, 7, 0, Math.PI * 2);
      ctx.fillStyle = "#b8f36b";
      ctx.fill();
      ctx.strokeStyle = "#0b0f0d";
      ctx.lineWidth = 2;
      ctx.stroke();

      ctx.fillStyle = "#edf2ee";
      ctx.font = "600 11px ui-monospace, monospace";
      ctx.fillText(detail.summary.player_id + (weaponRaised ? " [RAISED]" : ""), sp.x + 11, sp.y + 4);
    }

    // Target marker
    const tgtPos = activeFrame?.target_position || ctxSnap?.target?.position;
    if (tgtPos && detail.summary.target_player_id) {
      const sp = toScreen(tgtPos);
      ctx.beginPath();
      ctx.arc(sp.x, sp.y, 7, 0, Math.PI * 2);
      ctx.fillStyle = "#83b8ef";
      ctx.fill();
      ctx.strokeStyle = "#0b0f0d";
      ctx.lineWidth = 2;
      ctx.stroke();

      ctx.fillStyle = "#bad8f7";
      ctx.font = "600 11px ui-monospace, monospace";
      ctx.fillText(detail.summary.target_player_id, sp.x + 11, sp.y + 4);
    }

    // Scale bar bottom-right
    const barMeters = scale > 4 ? 10 : scale > 1.5 ? 25 : 50;
    const barPx = barMeters * scale;
    ctx.strokeStyle = "#93a197";
    ctx.lineWidth = 2;
    ctx.beginPath();
    ctx.moveTo(w - 20 - barPx, h - 18);
    ctx.lineTo(w - 20, h - 18);
    ctx.stroke();
    ctx.fillStyle = "#93a197";
    ctx.font = "10px ui-monospace, monospace";
    ctx.fillText(`${barMeters} m`, w - 20 - barPx, h - 23);
  }

  return { init, setIncident, render };
})();
