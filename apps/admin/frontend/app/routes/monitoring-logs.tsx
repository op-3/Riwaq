import empty from "@riwaq/assets/illustrations/empty-list.svg";
import { useState } from "react";
import { useSearchParams } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Button, Card, Dialog, Field, FilterSelect, IconButton, SearchInput, Segmented, StateMessage, Switch, TextInput, cx } from "@riwaq/ui";
import { MonitoringTop, NoAgent, Stale, steady, useAgentNames, useRefresh } from "../components/monitoring-parts";
import { api, type AgentConnection, type LogLine } from "../lib/api";
import { buckets, matches, parse, render, type Entry, type Level } from "../lib/logs";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/monitoring-logs";

type Sources = { agent: AgentConnection; services: string[] };
const GROUPS = ["all", "apps", "signin", "infrastructure", "system", "errors"] as const;
type Group = (typeof GROUPS)[number];
const RANGES = [15, 60, 360, 1440] as const;
/** The Agent returns at most this many of the newest lines of each service. */
const TAIL = 2000;
const SHOWN = 500;

function groupOf(service: string): Exclude<Group, "all" | "errors"> {
  if (service === "keycloak") return "signin";
  if (["postgres", "valkey", "caddy", "rustfs", "drive-preview"].includes(service)) return "infrastructure";
  if (service === "agent") return "system";
  return "apps";
}

function settings(url: URL) {
  const p = url.searchParams;
  const group = (GROUPS as readonly string[]).includes(p.get("group") ?? "") ? (p.get("group") as Group) : "all";
  const range = RANGES.find((r) => String(r) === p.get("range")) ?? 15;
  const level = ["error", "warn", "info", "debug"].includes(p.get("level") ?? "") ? (p.get("level") as Level) : "all";
  return { group, range, level, service: p.get("service") ?? "all", q: p.get("q") ?? "" };
}
type Settings = ReturnType<typeof settings>;

/** Reads the lines of every service the settings name, newest first. A service that can't be read is named. */
async function read(sources: Sources, s: Settings, since: Date, signal?: AbortSignal) {
  const names = sources.services.filter((n) => (s.service === "all" || s.service === n) && (s.group === "all" || s.group === "errors" || groupOf(n) === s.group));
  const failed: string[] = [];
  const all = await Promise.all(names.map(async (n) => {
    try {
      const r = await api.get<{ items: LogLine[] }>(`/monitoring/services/${encodeURIComponent(n)}/logs`, { tail: TAIL, since: since.toISOString().replace(/\.\d+Z$/, "Z") }, signal);
      return r.items.map((l) => parse(n, l));
    } catch (error) {
      if (signal?.aborted) throw error;
      failed.push(n);
      return [];
    }
  }));
  const level = s.group === "errors" ? "error" : s.level;
  const entries = all.flat()
    .filter((e) => (level === "all" || e.level === level) && (!s.q || matches(e, s.q)))
    .sort((a, b) => b.at.localeCompare(a.at));
  return { entries, failed };
}

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const url = new URL(request.url);
  const s = settings(url);
  return steady(`logs:${url.search}`, async () => {
    const sources = await api.get<Sources>("/monitoring/logs", undefined, request.signal);
    const to = new Date(), from = new Date(to.getTime() - s.range * 60_000);
    const got = sources.agent.state === "connected" ? await read(sources, s, from, request.signal) : { entries: [], failed: [] };
    return { sources, settings: s, from: from.toISOString(), to: to.toISOString(), ...got };
  }, request.signal);
}

const clock = new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", second: "2-digit", fractionalSecondDigits: 3, hour12: false });
const LEVEL_TONE: Record<Level, string> = { error: "text-pink", warn: "text-warn-dot", info: "text-lav", debug: "text-on-dark-muted" };
const BAR_TONE = { error: "bg-bad-dot", warn: "bg-warn-dot" } as const;

export default function MonitoringLogs({ loaderData: { data, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useAgentNames();
  const [, setParams] = useSearchParams();
  const [live, setLive] = useState(true);
  const [open, setOpen] = useState<number | null>(null);
  const [exporting, setExporting] = useState(false);
  const [query, setQuery] = useState(data.settings.q);
  useRefresh(live ? 5000 : 24 * 3600_000);
  const s = data.settings;
  const set = (key: string, value: string, fallback: string) => setParams((p) => { if (value === fallback) p.delete(key); else p.set(key, value); return p; }, { replace: true });
  const from = new Date(data.from).getTime(), to = new Date(data.to).getTime();
  const bars = buckets(data.entries, from, to, 30);
  const top = Math.max(1, ...bars.map((b) => b.count));
  const shown = data.entries.slice(0, SHOWN);
  const connected = data.sources.agent.state === "connected";

  return (
    <>
      <title>{`${t("logs.title")} · Riwaq Admin`}</title>
      <MonitoringTop actions={connected && (
        <div className="flex items-center gap-8">
          <span className="inline-flex items-center gap-6 text-small">
            <span aria-hidden className={cx("size-8 rounded-pill", live ? "bg-ok-dot" : "bg-line-2")} />
            {live ? t("logs.live") : t("logs.paused")}
          </span>
          <IconButton icon={live ? "pause" : "play"} label={live ? t("logs.pause") : t("logs.resume")} onClick={() => setLive(!live)} />
          <Button kind="secondary" icon="download" onClick={() => setExporting(true)}>{t("logs.export")}</Button>
        </div>
      )} />
      <Stale stale={stale} />
      {!connected ? <Card><NoAgent agent={data.sources.agent} /></Card> : (
        <>
          <div role="group" aria-label={t("logs.groups.label")} className="mb-16 flex flex-wrap gap-8">
            {GROUPS.map((g) => (
              <button key={g} type="button" aria-pressed={s.group === g} onClick={() => set("group", g, "all")}
                className={cx("h-36 rounded-pill px-16 text-small transition-colors", s.group === g ? "bg-lav font-medium" : "bg-surface hover:bg-canvas")}>{t(`logs.groups.${g}`)}</button>
            ))}
          </div>
          <form className="mb-20 flex flex-wrap items-center gap-10" onSubmit={(e) => { e.preventDefault(); set("q", query.trim(), ""); }}>
            <SearchInput label={t("logs.search")} value={query} onChange={(e) => setQuery(e.target.value)} onBlur={() => set("q", query.trim(), "")} className="min-w-240 flex-1" />
            <FilterSelect label={t("logs.range")} value={String(s.range)} onChange={(v) => set("range", v, "15")}
              options={RANGES.map((r) => ({ value: String(r), label: t(`logs.ranges.m${r}`) }))} />
            <FilterSelect label={t("logs.severity")} value={s.group === "errors" ? "error" : s.level} onChange={(v) => set("level", v, "all")}
              options={["all", "error", "warn", "info", "debug"].map((l) => ({ value: l, label: t(`logs.levels.${l}`) }))} />
            <FilterSelect label={t("logs.service")} value={s.service} onChange={(v) => set("service", v, "all")}
              options={[{ value: "all", label: t("logs.levels.all") }, ...data.sources.services.map((n) => ({ value: n, label: names.service(n) }))]} />
          </form>

          <figure className="mb-16" aria-label={t("logs.chart", { n: format.number(data.entries.length) })}>
            <div className="flex h-96 items-end gap-4" aria-hidden>
              {bars.map((b, i) => (
                <div key={i} className={cx("min-h-4 flex-1 rounded-t-xs", b.worst === "error" || b.worst === "warn" ? BAR_TONE[b.worst] : "bg-lav-deep/60")}
                  style={{ height: `${b.count === 0 ? 0 : Math.max(6, (b.count / top) * 100)}%` }} />
              ))}
            </div>
            <figcaption className="mt-8 flex flex-wrap justify-between gap-8 text-caption text-muted">
              <span><bdi>{format.time(data.from)}</bdi> – <bdi>{format.time(data.to)}</bdi></span>
              <span>{t("logs.kept")}</span>
            </figcaption>
          </figure>

          {data.failed.length > 0 && (
            <p role="status" className="mb-12 text-small text-muted">{t("logs.unread", { services: data.failed.map(names.service).join(t("monitor.comma")) })}</p>
          )}

          <Card dark className="p-12">
            {shown.length === 0 ? (
              <StateMessage art={empty} title={t("logs.none")}>{t("logs.noneHint")}</StateMessage>
            ) : (
              <ol className="text-small" dir="ltr">
                {shown.map((e, i) => (
                  <li key={`${e.at}-${e.service}-${i}`}>
                    <button type="button" aria-expanded={open === i} onClick={() => setOpen(open === i ? null : i)}
                      className={cx("grid w-full grid-cols-[96px_56px_120px_minmax(0,1fr)] gap-12 rounded-sm px-8 py-6 text-start hover:bg-white/5 max-md:grid-cols-[96px_minmax(0,1fr)]", open === i && "bg-white/10")}>
                      <time dateTime={e.at} className="tabular-nums text-on-dark-muted">{clock.format(new Date(e.at))}</time>
                      <span className={cx("font-medium max-md:hidden", e.level ? LEVEL_TONE[e.level] : "text-on-dark-muted")}>{e.level ? e.level.toUpperCase() : "—"}</span>
                      <span className="truncate text-on-dark-muted max-md:hidden">{e.service}</span>
                      <span className={cx("min-w-0", open === i ? "whitespace-pre-wrap break-all" : "truncate")}>{open === i ? e.text : e.message}</span>
                    </button>
                  </li>
                ))}
              </ol>
            )}
          </Card>
          {data.entries.length > SHOWN && <p className="mt-12 text-small text-muted">{t("logs.more", { shown: format.number(SHOWN), n: format.number(data.entries.length) })}</p>}
          {exporting && <ExportLogs sources={data.sources} settings={s} from={data.from} to={data.to} onClose={() => setExporting(false)} />}
        </>
      )}
    </>
  );
}

/** For <input type="datetime-local">: the reader's own time, to the minute. */
const local = (iso: string) => { const d = new Date(iso); d.setMinutes(d.getMinutes() - d.getTimezoneOffset()); return d.toISOString().slice(0, 16); };

function ExportLogs({ sources, settings: s, from, to, onClose }: { sources: Sources; settings: Settings; from: string; to: string; onClose: () => void }) {
  const { t, format } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const [start, setStart] = useState(local(from));
  const [end, setEnd] = useState(local(to));
  const [kind, setKind] = useState<"json" | "csv" | "text">("json");
  const [hide, setHide] = useState(true);
  const [written, setWritten] = useState<number | null>(null);
  const submit = () => run(async () => {
    const a = new Date(start), b = new Date(end);
    if (!(a < b)) throw new Error("range");
    const { entries } = await read(sources, s, a);
    const chosen = entries.filter((e: Entry) => new Date(e.at) <= b).reverse();
    const blob = new Blob([render(chosen, kind, hide)], { type: kind === "json" ? "application/x-ndjson" : kind === "csv" ? "text/csv" : "text/plain" });
    const link = document.createElement("a");
    link.href = URL.createObjectURL(blob);
    link.download = `riwaq-logs-${start.replace(/[-:T]/g, "")}.${kind === "json" ? "jsonl" : kind === "csv" ? "csv" : "log"}`;
    link.click();
    URL.revokeObjectURL(link.href);
    setWritten(chosen.length);
  }, "");
  return (
    <Dialog icon="download" width={560} title={t("logs.exportTitle")} description={t("logs.exportHint", { n: format.number(TAIL) })} onClose={onClose} onSubmit={() => void submit()}
      footer={<><Button kind="ghost" onClick={onClose}>{written === null ? t("shell.cancel") : t("shell.close")}</Button><Button type="submit" icon="download" loading={busy}>{t("logs.export")}</Button></>}>
      {failure}
      {written !== null && <p role="status" className="mb-12 text-small">{t("logs.written", { n: format.number(written) })}</p>}
      <div className="grid gap-12 md:grid-cols-2">
        <Field label={t("logs.from")}><TextInput type="datetime-local" value={start} max={end} onChange={(e) => setStart(e.target.value)} required /></Field>
        <Field label={t("logs.to")}><TextInput type="datetime-local" value={end} min={start} onChange={(e) => setEnd(e.target.value)} required /></Field>
      </div>
      <div className="mt-16 flex items-center gap-12">
        <span className="text-small">{t("logs.format")}</span>
        <Segmented label={t("logs.format")} value={kind} onChange={setKind} options={[{ value: "json", label: "JSON" }, { value: "csv", label: "CSV" }, { value: "text", label: t("logs.text") }]} />
      </div>
      <div className="mt-16 flex items-center justify-between gap-12">
        <span className="min-w-0">
          <span className="block text-small font-medium">{t("logs.hide")}</span>
          <span className="block text-caption text-muted">{t("logs.hideHint")}</span>
        </span>
        <Switch checked={hide} onChange={setHide} label={t("logs.hide")} />
      </div>
    </Dialog>
  );
}
