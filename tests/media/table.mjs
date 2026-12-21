// Prints scenario summaries as Markdown tables: node tests/media/table.mjs [name ...] (default: every run).
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join, resolve } from "node:path";

const out = resolve(process.env.RIWAQ_BENCH_OUT ?? ".local/media-bench", "runs");
const names = process.argv.slice(2).length ? process.argv.slice(2) : readdirSync(out).filter((n) => existsSync(join(out, n, "summary.json")));
const f = (v, d = 0) => (v === null || v === undefined ? "–" : typeof v === "number" ? v.toFixed(d) : String(v));

for (const n of names) {
  const s = JSON.parse(readFileSync(join(out, n, "summary.json"), "utf8"));
  console.log(`\n### ${n}: ${s.about}\n`);
  console.log("| who | modes | first media s | send kbps | recv kbps | sent | limited | rtt | quality | errors |");
  console.log("|---|---|---|---|---|---|---|---|---|---|");
  for (const [slot, p] of Object.entries(s.people)) {
    const modes = p.modes.map((m) => `${m.at}s ${m.mode ?? "?"}${m.host ? "@" + m.host : ""} (${m.reason ?? ""})`).join(" → ");
    console.log(`| ${slot} | ${modes} | ${f(p.firstMediaS, 1)} | ${f(p.sendKbps)} | ${f(p.recvKbps)} | ${f(p.sentHeight)}p${f(p.sentFps)} | ${p.limited.join(",") || "–"} | ${f(p.rttMs)} | ${Object.entries(p.quality).map(([k, v]) => `${k} ${v}`).join(", ")} | ${p.errors.length} |`);
  }
  console.log("\n| receiver ← sender | fps | height | delay p50 ms | delay p95 ms | s without frames | loss % | relayed |");
  console.log("|---|---|---|---|---|---|---|---|");
  for (const [slot, p] of Object.entries(s.people))
    for (const [from, r] of Object.entries(p.from))
      console.log(`| ${slot} ← ${from} | ${f(r.fps)} | ${f(r.height)} | ${f(r.delayP50ms)} | ${f(r.delayP95ms)} | ${r.secondsWithoutFrames} | ${f(r.lossPct, 1)} | ${r.relayed ? "yes" : "no"} |`);
  if (s.events.length) console.log((s.eventClock === "first_sample" ? "\nEvents (timed from the first sample: recovery may read up to 3 s short): " : "\nEvents: ") + s.events.map((e) => `${e.at.toFixed(0)}s ${e.net ? e.net[0] : e.rebind ? "rebind" : e.kill ? "kill " + e.kill : e.livekit ? "media server " + e.livekit : e.needs ?? ""} ${e.slot ?? ""} (media back after ${f(e.mediaGapS, 1)} s)`).join("; "));
  const u = Object.entries(s.usage).map(([c, v]) => `${c} ${f(v.cpuMean)}% (max ${f(v.cpuMax)}%)`).join(", ");
  if (u) console.log("\nCPU (100% = one thread): " + u);
}
