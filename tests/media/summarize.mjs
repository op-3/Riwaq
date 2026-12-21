// Reduces a scenario's samples to what the report needs. Every figure is computed from what the browsers and
// Docker measured during the run; nothing is estimated.

const median = (a) => {
  const v = a.filter((x) => Number.isFinite(x)).sort((x, y) => x - y);
  return v.length ? v[Math.floor(v.length / 2)] : null;
};
const mean = (a) => {
  const v = a.filter((x) => Number.isFinite(x));
  return v.length ? +(v.reduce((x, y) => x + y, 0) / v.length).toFixed(1) : null;
};
const max = (a) => {
  const v = a.filter((x) => Number.isFinite(x));
  return v.length ? Math.max(...v) : null;
};

export function summarize(r) {
  const nameOf = {};
  for (const [slot, ss] of Object.entries(r.samples)) for (const s of ss) if (s.self) nameOf[s.self] = slot;
  const out = { name: r.name, about: r.about, people: {}, usage: {}, events: r.events };
  for (const [slot, all] of Object.entries(r.samples)) {
    const ss = all.filter((s) => s.t);
    const errors = all.filter((s) => s.error || s.console).map((s) => s.error ?? s.console).slice(0, 5);
    const t0 = ss[0]?.t;
    const modes = [];
    for (const s of ss) {
      const last = modes[modes.length - 1];
      if (!last || last.epoch !== s.epoch || last.mode !== s.mode) modes.push({ at: +((s.t - t0) / 1000).toFixed(0), mode: s.mode ?? null, epoch: s.epoch, reason: s.modeReason, host: s.host ? nameOf[s.host] ?? s.host : undefined });
    }
    const switches = [...new Set(ss.map((s) => s.lastSwitchMs).filter((x) => x))];
    // What this participant received from each other one, after the first 10 s (the congestion controller's ramp).
    const settled = ss.filter((s) => s.t - t0 > 10_000);
    const from = {};
    const peers = new Set(settled.flatMap((s) => Object.keys(s.seen ?? {})));
    for (const p of peers) {
      const per = settled.map((s) => s.seen?.[p]).filter(Boolean);
      const legs = settled.map((s) => s.legs?.[p] ?? s.legs?.server).filter(Boolean);
      const [who, what] = p.split("/");
      from[(nameOf[who] ?? who) + (what ? "/" + what : "")] = {
        fps: mean(per.map((x) => x.frames)),
        height: median(per.map((x) => x.height)),
        delayP50ms: median(per.map((x) => x.delayP50)),
        delayP95ms: max(per.map((x) => x.delayP95)),
        secondsWithoutFrames: per.filter((x) => x.frames === 0).length,
        lossPct: mean(legs.map((l) => l.lossPct)),
        relayed: legs.some((l) => l.relayed),
      };
    }
    const legs = settled.flatMap((s) => Object.values(s.legs ?? {}));
    const own = settled.map((s) => Object.values(s.legs ?? {}));
    out.people[slot] = {
      errors,
      firstMediaS: (() => { const s = ss.find((x) => Object.values(x.seen ?? {}).some((v) => v.frames > 0)); return s ? +((s.t - t0) / 1000).toFixed(1) : null; })(),
      modes, switchMs: switches,
      quality: Object.fromEntries(Object.entries(settled.reduce((a, s) => ((a[s.quality?.level ?? "?"] = (a[s.quality?.level ?? "?"] ?? 0) + 1), a), {}))),
      causes: [...new Set(settled.map((s) => s.quality?.cause).filter(Boolean))],
      sendKbps: mean(own.map((ls) => ls.reduce((a, l) => a + l.sendKbps, 0))),
      recvKbps: mean(own.map((ls) => ls.reduce((a, l) => a + l.recvKbps, 0))),
      sentHeight: median(legs.map((l) => l.sentHeight)),
      sentFps: median(legs.map((l) => l.sentFps)),
      limited: [...new Set(legs.map((l) => l.limited).filter((x) => x && x !== "none"))],
      rttMs: median(legs.map((l) => l.rttMs)),
      freezes: legs.reduce((a, l) => a + (l.freezes ?? 0), 0),
      from,
    };
  }
  // Recovery after each event: when every affected receiver had frames again from everyone, counted from the event.
  // Events are timed from the start of the scenario, which runs recorded before 2026-12-21 lack: for those the
  // first sample of whoever started first stands in, about 2.5 s late (a browser's start), and the result says so.
  out.eventClock = r.started ? "start" : "first_sample";
  const t0 = r.started ?? Math.min(...Object.values(r.samples).map((ss) => ss.find((s) => s.t)?.t ?? Infinity));
  for (const e of r.events) {
    const at = e.at * 1000;
    let back = null;
    for (const [, ss] of Object.entries(r.samples)) {
      if (!ss.some((s) => s.t) || !Number.isFinite(t0)) continue;
      const after = ss.filter((s) => s.t && s.t - t0 >= at - 1000);
      const firstGap = after.findIndex((s) => Object.values(s.seen ?? {}).some((v) => v.frames === 0));
      if (firstGap < 0) continue;
      // Only people still in the meeting count: someone who left (or whose browser died) sends nothing again.
      const present = (s) => Object.entries(s.seen ?? {}).filter(([id]) => !s.peers || s.peers.some((p) => p.id === id.split("/")[0]));
      const resume = after.slice(firstGap).findIndex((s) => present(s).length > 0 && present(s).every(([, v]) => v.frames > 5));
      // From the event itself, not from the first sample that showed the gap: that would hide the time before it.
      if (resume >= 0) back = Math.max(back ?? 0, (after[firstGap + resume].t - (t0 + at)) / 1000);
    }
    e.mediaGapS = back;
  }
  const containers = new Set(r.usage.flatMap((u) => Object.keys(u).filter((k) => k !== "t")));
  for (const c of containers) {
    const cpu = r.usage.map((u) => u[c]?.cpu);
    if (max(cpu) === null || max(cpu) < 0.5) continue;
    const last = [...r.usage].reverse().find((u) => u[c]);
    out.usage[c] = { cpuMean: mean(cpu), cpuMax: max(cpu), mem: last?.[c]?.mem, net: last?.[c]?.net };
  }
  return out;
}
