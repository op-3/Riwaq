import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useState } from "react";
import { useSearchParams } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Avatar, Bars, Button, Card, Checkbox, cx, DataList, Dialog, FilterSelect, StatTile, StateMessage, Table, Tabs, TwoLine } from "@riwaq/ui";
import { Encrypted, loadDepartments, MeetProblem, MeetTop, QualityBars, serverName, ShareBar, useMinutes, useModeName } from "../components/meet-parts";
import { departmentOptions, Search, useNames } from "../components/people-parts";
import { ServerEvents } from "../components/server-parts";
import { useActionName } from "../lib/action-name";
import { api, download, type AuditEvent, type Department } from "../lib/api";
import { useCan } from "../lib/me";
import { fromMeet, pctQuality, type MeetReport, type Server } from "../lib/meet";
import { useAction } from "../lib/use-action";
import { Details } from "./audit";
import { ServerTable } from "./meet-servers";
import type { Route } from "./+types/meet-reports";

const KINDS = ["meetings", "attendance", "usage", "quality", "infrastructure", "events"] as const;
type Kind = (typeof KINDS)[number];
const DAYS = ["7", "30", "90"];
const period = (q: URLSearchParams) => { const days = DAYS.includes(q.get("days") ?? "") ? Number(q.get("days")) : 30; return { from: new Date(Date.now() - days * 86_400_000).toISOString(), until: new Date().toISOString() }; };

export async function clientLoader({ request, params }: Route.ClientLoaderArgs) {
  const q = new URL(request.url).searchParams, signal = request.signal;
  const department = q.get("department") ?? "", { from, until } = period(q);
  const events = params.kind === "events";
  const [loaded, departments] = await Promise.all([
    fromMeet(async () => {
      const [report, servers, audit] = await Promise.all([
        api.get<MeetReport>("/meet/reports", { from, until, department }, signal), api.get<{ items: Server[] }>("/meet/servers", undefined, signal),
        // What people and administrators did is in the organization's audit log, together with everything else.
        events ? api.get<{ items: AuditEvent[]; nextCursor: string | null }>("/audit", { app: "meet", since: from, search: q.get("search"), cursor: q.get("cursor"), pageSize: 50 }, signal) : null,
      ]);
      return { report, servers: servers.items, audit };
    }),
    loadDepartments(signal),
  ]);
  return { loaded, departments };
}

export default function MeetReports({ loaderData: { loaded, departments }, params }: Route.ComponentProps) {
  const { t, lang } = useI18n();
  const can = useCan();
  const [q, setQ] = useSearchParams();
  const [exporting, setExporting] = useState(false);
  const kind: Kind = KINDS.find((k) => k === params.kind) ?? "meetings";
  const set = (key: string, value: string) => setQ((prev) => { const next = new URLSearchParams(prev); if (value) next.set(key, value); else next.delete(key); if (key !== "cursor") next.delete("cursor"); return next; }, { replace: true });
  const data = loaded.data, query = q.size ? `?${q}` : "";
  return (
    <>
      <title>{`${t("meet.tabs.reports")} · Riwaq Admin`}</title>
      <MeetTop title={t("meet.tabs.reports")} />
      {!data ? <MeetProblem problem={loaded.problem} /> : (
        <>
          <Tabs label={t("meet.tabs.reports")} items={KINDS.filter((k) => k !== "events" || can("audit", "view")).map((k) => ({ to: (k === "meetings" ? "/meet/reports" : `/meet/reports/${k}`) + query, label: t(`meet.rep.${k}`), end: true }))} />
          <div className="mb-16 flex flex-wrap items-center gap-8">
            <FilterSelect label={t("audit.period")} value={q.get("days") ?? "30"} onChange={(v) => set("days", v === "30" ? "" : v)} options={DAYS.map((d) => ({ value: d, label: t("audit.days", { count: Number(d) }) }))} />
            {kind !== "infrastructure" && kind !== "events" && departments.length > 0 && <FilterSelect label={t("meet.rep.department")} value={q.get("department") ?? ""} onChange={(v) => set("department", v)} options={departmentOptions(departments, lang, t("meet.rep.allDepartments"))} />}
            {kind === "events" && <Search label={t("meet.rep.searchEvents")} value={q.get("search") ?? ""} onChange={(v) => set("search", v)} />}
            <span className="ms-auto"><Button kind="secondary" icon="download" onClick={() => setExporting(true)}>{t("audit.export")}</Button></span>
          </div>
          {data.report.truncated && <div className="mb-16"><Alert tone="warn" title={t("meet.rep.truncated")}>{t("meet.rep.truncatedHint")}</Alert></div>}
          {kind === "meetings" && <Meetings report={data.report} />}
          {kind === "attendance" && <Attendance report={data.report} departments={departments} />}
          {kind === "usage" && <UsageReport report={data.report} />}
          {kind === "quality" && <QualityReport report={data.report} />}
          {kind === "infrastructure" && <Infrastructure report={data.report} servers={data.servers} />}
          {kind === "events" && data.audit && <AuditList audit={data.audit} older={(c) => set("cursor", c)} first={!q.has("cursor")} />}
          {exporting && <Export events={kind === "events"} range={period(q)} department={q.get("department") ?? ""} search={q.get("search") ?? ""} onClose={() => setExporting(false)} />}
        </>
      )}
    </>
  );
}

function Export({ events, range, department, search, onClose }: { events: boolean; range: { from: string; until: string }; department: string; search: string; onClose: () => void }) {
  const { t, format } = useI18n();
  const [attendance, setAttendance] = useState(false);
  const { busy, run, failure } = useAction("inline");
  const save = () => void run(() => (events ? download("/audit/export", { app: "meet", since: range.from, search }) : download("/meet/reports/export", { ...range, department, attendance: attendance ? "yes" : "" })), t("audit.exported")).then((ok) => ok && onClose());
  return (
    <Dialog icon="download" title={t(events ? "meet.rep.exportEvents" : "meet.rep.exportTitle")} onClose={onClose} onSubmit={save} footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button icon="download" type="submit" loading={busy}>{t("audit.export")}</Button></>}>
      {failure}
      <DataList rows={[[t("meet.rep.dates"), t("meet.rep.range", { from: format.date(range.from), until: format.date(range.until) })], [t("meet.rep.format"), "CSV"]]} />
      {!events && <Checkbox label={t("meet.rep.withAttendance")} checked={attendance} onChange={setAttendance} />}
      <p className="text-caption text-muted">{t("meet.rep.exportLogged")}</p>
    </Dialog>
  );
}

const Tiles = ({ items }: { items: [string, React.ReactNode, React.ReactNode?][] }) => (
  <div className={cx("grid gap-12 md:grid-cols-2", items.length > 3 ? "lg:grid-cols-4" : "lg:grid-cols-3")}>{items.map(([label, value, note]) => <StatTile key={label} label={label} value={value} note={note} />)}</div>
);

function Meetings({ report: { meetings: m } }: { report: MeetReport }) {
  const { t, format } = useI18n();
  const minutes = useMinutes();
  const none = <StateMessage art={noResults} title={t("meet.rep.none")} />;
  return (
    <div className="flex flex-col gap-16">
      <Tiles items={[[t("meet.meetings"), format.number(m.count)], [t("meet.rep.total"), minutes(m.minutes), m.count > 0 && t("meet.average", { time: minutes(m.averageMinutes) })], [t("meet.people"), format.number(m.people), m.guests > 0 && t("meet.guestsN", { count: m.guests })], [t("meet.e2ee"), format.number(m.encrypted)]]} />
      <Table label={t("meet.meetings")} rows={m.rows} rowKey={(r) => r.sessionId} empty={none} columns={[
        { key: "title", header: t("meet.meeting"), cell: (r) => <span className="flex items-center gap-8 font-medium">{r.e2ee && <Encrypted />}<bdi>{r.title}</bdi></span> },
        { key: "org", header: t("meet.rep.organizer"), secondary: true, cell: (r) => <bdi>{r.organizer || "–"}</bdi> },
        { key: "at", header: t("meet.rep.started"), secondary: true, cell: (r) => <span className="whitespace-nowrap">{format.dateTime(r.startedAt)}</span> },
        { key: "len", header: t("meet.sup.length"), cell: (r) => <span className="whitespace-nowrap">{r.endedAt ? minutes(r.minutes) : t("meet.rep.running")}</span> },
        { key: "people", header: t("meet.people"), secondary: true, cell: (r) => format.number(r.people) },
        { key: "guests", header: t("meet.guests"), secondary: true, cell: (r) => format.number(r.guests) },
        { key: "rec", header: t("meet.rep.recorded"), secondary: true, cell: (r) => t(r.recorded ? "meet.yes" : "meet.no") },
        { key: "q", header: t("meet.qualityTitle"), cell: (r) => <QualityBars quality={pctQuality(r.goodPct)} /> },
      ]} />
    </div>
  );
}

function Attendance({ report, departments }: { report: MeetReport; departments: Department[] }) {
  const { t, format } = useI18n();
  const minutes = useMinutes(), names = useNames();
  const name = (id: string) => { if (id === "guests") return t("meet.guests"); const d = departments.find((x) => x.id === id); return d ? names.department(d) : t("meet.rep.noDepartment"); };
  return (
    <div className="flex flex-col gap-12">
      <Table label={t("meet.rep.attendance")} rows={report.attendance} rowKey={(a) => a.departmentId} empty={<StateMessage art={noResults} title={t("meet.rep.none")} />} columns={[
        { key: "d", header: t("meet.rep.department"), cell: (a) => <span className="font-medium"><bdi>{name(a.departmentId)}</bdi></span> },
        { key: "p", header: t("meet.people"), cell: (a) => format.number(a.people) },
        { key: "m", header: t("meet.meetings"), cell: (a) => format.number(a.meetings) },
        { key: "t", header: t("meet.rep.time"), cell: (a) => minutes(a.minutes) },
      ]} />
      <p className="text-caption text-muted">{t("meet.rep.attendanceHint")}</p>
    </div>
  );
}

function UsageReport({ report: r }: { report: MeetReport }) {
  const { t, format } = useI18n();
  const modeName = useModeName();
  const step = r.meetings.days.length > 45 ? 7 : 1;
  const bars = Array.from({ length: Math.ceil(r.meetings.days.length / step) }, (_, i) => { const part = r.meetings.days.slice(i * step, (i + 1) * step); return { label: String(Number(part[0]!.day.slice(8))), value: part.reduce((n, d) => n + d.people, 0) }; });
  return (
    <div className="flex flex-col gap-12">
      <Card title={t(step === 7 ? "meet.rep.peopleWeek" : "meet.rep.peopleDay")}>{bars.length ? <Bars label={t(step === 7 ? "meet.rep.peopleWeek" : "meet.rep.peopleDay")} bars={bars} height={130} /> : <p className="text-small text-muted">{t("meet.nothingYet")}</p>}</Card>
      <div className="grid gap-12 lg:grid-cols-2">
        <Card title={t("meet.rep.modes")}><ShareBar label={t("meet.rep.modes")} parts={(["sfu", "direct", "host"] as const).map((m) => ({ label: modeName(m), value: r.usage.modeSeconds[m] ?? 0 }))} /></Card>
        <Card title={t("meet.rep.features")}>
          <DataList rows={(["share", "recording", "captions", "breakout"] as const).map((f) => [t(`meet.rep.f_${f}`), <>{t("meet.meetingsN", { count: r.usage.features[f] ?? 0 })}{r.meetings.count > 0 && <span className="text-muted"> · {format.percent((r.usage.features[f] ?? 0) / r.meetings.count)}</span>}</>])} />
        </Card>
      </div>
      <Card title={t("meet.tabs.recordings")}><DataList rows={[[t("meet.rep.recorded"), format.number(r.usage.recorded)], [t("meet.rep.notSaved"), format.number(r.usage.recordingFailures)]]} /></Card>
    </div>
  );
}

function QualityReport({ report: { quality: q, meetings } }: { report: MeetReport }) {
  const { t, format } = useI18n();
  const all = q.goodSeconds + q.fairSeconds + q.poorSeconds;
  const share = (n: number) => (all > 0 ? format.percent(n / all) : t("meet.notMeasured"));
  return (
    <div className="flex flex-col gap-12">
      <Tiles items={[[t("meet.rep.good"), share(q.goodSeconds)], [t("meet.rtt"), q.rttMs === undefined ? t("meet.notMeasured") : t("meet.ms", { n: Math.round(q.rttMs) })], [t("meet.loss"), q.lossPct === undefined ? t("meet.notMeasured") : t("meet.pct", { n: Math.round(q.lossPct * 10) / 10 })], [t("meet.rep.reconnects"), format.number(q.reconnects), meetings.count > 0 && t("meet.meetingsN", { count: meetings.count })]]} />
      <div className="grid gap-12 lg:grid-cols-2">
        <Card title={t("meet.rep.timeAt")}><ShareBar label={t("meet.rep.timeAt")} parts={[{ label: t("meet.quality.good"), value: q.goodSeconds }, { label: t("meet.quality.fair"), value: q.fairSeconds }, { label: t("meet.quality.poor"), value: q.poorSeconds }]} />{all > 0 && <p className="mt-12 text-small text-muted">{t("meet.rep.relayed", { pct: format.percent(q.relayedSeconds / all) })}</p>}</Card>
        <Card title={t("meet.rep.causes")}><ShareBar label={t("meet.rep.causes")} parts={["local", "remote", "device", "server", "relay"].map((c) => ({ label: t(`meet.causes.${c}`), value: q.causeSeconds[c] ?? 0 }))} /></Card>
      </div>
      <Card title={t("meet.rep.networks")}>
        <Table flat label={t("meet.rep.networks")} rows={q.networks} rowKey={(n) => n.network} empty={<p className="py-8 text-small text-muted">{t("meet.nothingYet")}</p>} columns={[
          { key: "n", header: t("meet.network"), cell: (n) => <bdi dir="ltr">{n.network || t("meet.unknown")}</bdi> },
          { key: "p", header: t("meet.people"), cell: (n) => format.number(n.people) },
          { key: "g", header: t("meet.rep.good"), cell: (n) => { const s = n.goodSeconds + n.fairSeconds + n.poorSeconds; return s > 0 ? format.percent(n.goodSeconds / s) : "–"; } },
        ]} />
      </Card>
      <Card title={t("meet.rep.ended")}>{Object.keys(q.endedReasons).length === 0 ? <p className="text-small text-muted">{t("meet.nothingYet")}</p> : <DataList rows={Object.entries(q.endedReasons).sort((a, b) => b[1] - a[1]).map(([k, n]) => [t(`meet.ends.${k || "empty"}`), format.number(n)])} />}</Card>
    </div>
  );
}

function Infrastructure({ report, servers }: { report: MeetReport; servers: Server[] }) {
  const { t, format } = useI18n();
  const name = (id: string) => serverName(servers, id, t("meet.builtinServer")) || t("meet.unknown");
  const peaks = report.servers, busiest = peaks.reduce<(typeof peaks)[number] | null>((a, b) => (!a || b.peakCpuPct > a.peakCpuPct ? b : a), null);
  return (
    <div className="flex flex-col gap-12">
      <ServerTable servers={servers} />
      <Card title={t("meet.rep.peak")} action={busiest && <span className="text-caption text-muted">{t("meet.rep.busiest", { when: format.dateTime(busiest.peakHour) })}</span>}>
        {peaks.length ? <Bars label={t("meet.rep.peak")} height={110} highlight={peaks.indexOf(busiest!)} bars={peaks.map((p) => ({ label: name(p.serverId), value: Math.round(p.peakCpuPct) }))} /> : <p className="text-small text-muted">{t("meet.rep.noPeak")}</p>}
      </Card>
      {peaks.filter((p) => p.peakCpuPct >= 80).map((p) => <Alert key={p.serverId} tone="warn" title={t("meet.rep.above", { name: name(p.serverId), pct: format.percent(p.peakCpuPct / 100) })}>{t("meet.rep.aboveHint")}</Alert>)}
      <Card title={t("meet.s.recent")}><ServerEvents events={report.serverEvents ?? []} named /></Card>
    </div>
  );
}

function AuditList({ audit, older, first }: { audit: { items: AuditEvent[]; nextCursor: string | null }; older: (cursor: string) => void; first: boolean }) {
  const { t, format } = useI18n();
  const action = useActionName();
  const [open, setOpen] = useState<AuditEvent | null>(null);
  return (
    <>
      <Table label={t("meet.rep.events")} rows={audit.items} rowKey={(e) => e.id} empty={<StateMessage art={noResults} title={t("meet.rep.noEvents")} />} columns={[
        { key: "what", header: t("audit.event"), cell: (e) => <button type="button" onClick={() => setOpen(e)} className="rounded-xs text-start hover:underline"><span className="block font-medium">{action(e.action)}</span><span className="block text-caption text-muted"><bdi>{e.resourceName}</bdi></span></button> },
        { key: "who", header: t("audit.who"), secondary: true, cell: (e) => (e.actorName ? <TwoLine title={e.actorName} lead={<Avatar name={e.actorName} size={34} />} /> : <span className="text-muted">–</span>) },
        { key: "at", header: t("audit.time"), secondary: true, cell: (e) => <span className="whitespace-nowrap text-muted">{format.dateTime(e.at)}</span> },
      ]} />
      <div className="mt-16 flex justify-end gap-8">
        {!first && <Button kind="secondary" onClick={() => older("")}>{t("audit.newest")}</Button>}
        {audit.nextCursor && <Button kind="secondary" onClick={() => older(audit.nextCursor!)}>{t("audit.older")}</Button>}
      </div>
      {open && <Details event={open} title={action(open.action)} onClose={() => setOpen(null)} />}
    </>
  );
}
