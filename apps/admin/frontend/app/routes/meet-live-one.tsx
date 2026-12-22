import { useState } from "react";
import { useNavigate } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Avatar, Badge, Button, Card, DataList, Dialog, Field, IconTile, Table, TextArea, TwoLine } from "@riwaq/ui";
import { MeetProblem, MeetTop, QualityBars, serverName, since, useMayMeet, useMinutes, useModeName } from "../components/meet-parts";
import { useRefresh } from "../components/monitoring-parts";
import { Decide, startWatching, WatchActions } from "../components/watch-parts";
import { api } from "../lib/api";
import { useCan } from "../lib/me";
import { fromMeet, type Connected, type LiveMeeting, type MeetingEvent, type Server, type Supervision, type Watch } from "../lib/meet";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/meet-live-one";

export function clientLoader({ params, request: { signal } }: Route.ClientLoaderArgs) {
  return fromMeet(async () => {
    const [meeting, servers, watches, supervision] = await Promise.all([
      // A meeting that ended is no error: the page says so.
      api.get<LiveMeeting>(`/meet/live/${params.id}`, undefined, signal).catch((e) => { if (e instanceof ApiError && e.status === 404) return null; throw e; }),
      api.get<{ items: Server[] }>("/meet/servers", undefined, signal),
      api.get<Watch[]>("/meet/watches", undefined, signal).catch(() => [] as Watch[]), // only supervisors may read them
      api.get<Supervision>("/meet/supervision", undefined, signal).catch(() => null),
    ]);
    return { meeting, servers: servers.items, watches: watches.filter((w) => w.meetingId === params.id), supervision };
  });
}

export default function MeetLiveOne({ loaderData: { data, problem } }: Route.ComponentProps) {
  const { t } = useI18n();
  useRefresh(5_000);
  const parent = { to: "/meet/live", label: t("meet.tabs.live") };
  if (!data) return (<><title>{`${t("meet.tabs.live")} · Riwaq Admin`}</title><MeetTop title={t("meet.tabs.live")} /><MeetProblem problem={problem} /></>);
  if (!data.meeting) return (<><title>{`${t("meet.tabs.live")} · Riwaq Admin`}</title><MeetTop title={t("meet.over")} parent={parent} /><Alert title={t("meet.over")}>{t("meet.overHint")}</Alert></>);
  return <Meeting meeting={data.meeting} servers={data.servers} watches={data.watches} supervision={data.supervision} />;
}

function Meeting({ meeting: m, servers, watches, supervision }: { meeting: LiveMeeting; servers: Server[]; watches: Watch[]; supervision: Supervision | null }) {
  const { t, format } = useI18n();
  const may = useMayMeet(), can = useCan(), navigate = useNavigate();
  const minutes = useMinutes(), modeName = useModeName();
  const [open, setOpen] = useState<"end" | "ask" | null>(null);
  const { busy, run, failure } = useAction("inline");
  const start = useAction();
  const mine = watches.find((w) => w.mine && ["requested", "approved", "watching"].includes(w.state));
  const denied = watches.find((w) => w.mine);
  const [seen, setSeen] = useState<string | null>(null); // the refusal that was closed
  const decide = watches.find((w) => w.mayDecide);
  const supervisor = can("meet_watch", "create"), allowed = supervisor && Boolean(supervision?.settings.enabled) && !m.e2ee;
  const server = serverName(servers, m.server, t("meet.builtinServer"));
  const facts = [
    m.organizer && t("meet.hostIs", { name: m.organizer }), t("meet.peopleN", { count: m.people }), m.guests > 0 && t("meet.guestsN", { count: m.guests }),
    m.mode === "sfu" && server ? t("meet.serverIs", { name: server }) : modeName(m.mode), t("meet.runningFor", { time: minutes(since(m.since)) }),
  ].filter(Boolean).join(" · ");
  return (
    <>
      <title>{`${m.title} · Riwaq Admin`}</title>
      <MeetTop title={<bdi>{m.title}</bdi>} parent={{ to: "/meet/live", label: t("meet.tabs.live") }} />
      <div className="mb-16 flex flex-wrap items-center gap-10">
        <Badge tone={m.e2ee ? "info" : "ok"}>{t(m.e2ee ? "meet.e2ee" : "meet.inTransit")}</Badge>
        <span className="text-small text-muted">{facts}</span>
        <span className="ms-auto flex flex-wrap gap-8">
          {allowed && !mine && <Button kind="secondary" icon="eye" onClick={() => setOpen("ask")}>{t("meet.sup.watch")}</Button>}
          {may("change") && <Button kind="danger" onClick={() => setOpen("end")}>{t("meet.end")}</Button>}
        </span>
      </div>
      <div className="flex flex-col gap-12">
        {m.e2ee && <Alert title={t("meet.sup.cantAccess")}>{t("meet.sup.cantAccessHint")}</Alert>}
        {m.details.watched && <Alert tone="warn" title={t("meet.sup.watchedNow", { name: m.details.watched.name })}>{t("meet.sup.approvedBy", { name: m.details.watched.approver })}</Alert>}
        {mine && <WatchActions watch={mine} busy={start.busy} onStart={() => void startWatching(mine.id, start.run, t("meet.sup.opened"))} onStop={() => void start.run(() => api.post(`/meet/watches/${mine.id}/stop`), t("meet.sup.stopped"))} />}
        <div className="grid items-start gap-12 lg:grid-cols-[minmax(0,2.7fr)_minmax(0,1fr)]">
          <Card title={t("meet.connections")}><People people={m.details.people} /></Card>
          <Card title={t("meet.events")}><Events events={m.events} servers={servers} /></Card>
        </div>
      </div>
      {open === "end" && (
        <Dialog icon="phone-off" tone="bad" title={t("meet.endTitle", { title: m.title })} description={t("meet.endHint", { count: m.people })} onClose={() => setOpen(null)}
          onSubmit={() => void run(() => api.post(`/meet/live/${m.meetingId}/end`), t("meet.ended")).then((ok) => { if (ok) void navigate("/meet/live"); })}
          footer={<><Button kind="ghost" onClick={() => setOpen(null)}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("meet.end")}</Button></>}>{failure}</Dialog>
      )}
      {open === "ask" && supervision && <Ask meeting={m} supervision={supervision} onClose={() => setOpen(null)} />}
      {decide && seen !== decide.id && <Decide watch={decide} people={m.people} onClose={() => setSeen(decide.id)} />}
      {!mine && denied?.state === "denied" && seen !== denied.id && Date.now() - Date.parse(denied.decidedAt ?? "") < 15 * 60_000 && (
        <Dialog icon="circle-x" tone="bad" width={440} title={t("meet.sup.denied", { name: denied.decidedName })} description={<>{denied.decision && <p>{t("meet.sup.reasonIs", { reason: denied.decision })}</p>}<p>{t("meet.sup.nothingShown")}</p></>} onClose={() => setSeen(denied.id)} footer={<Button onClick={() => setSeen(denied.id)}>{t("meet.ok")}</Button>} />
      )}
      <p className="mt-14 text-caption text-muted">{t("meet.measuredBy", { at: format.time(new Date()) })}</p>
    </>
  );
}

function People({ people }: { people: Connected[] }) {
  const { t } = useI18n();
  const none = <span className="text-muted">–</span>;
  const video = (p: Connected) => (!p.media.cam ? (p.media.screen ? t("meet.screenOnly") : t("meet.audioOnly")) : p.report?.height ? <bdi dir="ltr">{p.report.height}p {Math.round(p.report.fps ?? 0)}</bdi> : none);
  const cause = (p: Connected) => {
    if (p.away) return t("meet.causes.away");
    const parts = [p.report?.cause && p.report.quality !== "good" ? t(`meet.causes.${p.report.cause}`) : "", p.report?.relayed ? t("meet.relayed") : ""].filter(Boolean);
    return parts.length ? parts.join(" · ") : none;
  };
  const about = (p: Connected) => [p.guest ? t("meet.guest") : "", p.breakout ? t("meet.inBreakout", { n: p.breakout }) : "", p.hosting ? t("meet.carries") : "", p.reconnects > 0 ? t("meet.reconnectsN", { count: p.reconnects }) : ""].filter(Boolean).join(" · ");
  return (
    <Table flat label={t("meet.connections")} rows={people.map((p, i) => ({ ...p, i }))} rowKey={(p) => p.i} columns={[
      { key: "who", header: t("meet.person"), cell: (p) => <TwoLine title={<bdi>{p.name}</bdi>} sub={about(p) || undefined} lead={p.guest ? <IconTile icon="mail" tone="blush" size={32} /> : <Avatar name={p.name} size={32} />} /> },
      { key: "q", header: t("meet.qualityTitle"), cell: (p) => <QualityBars quality={p.away ? "lost" : (p.report?.quality ?? null)} /> },
      { key: "rtt", header: t("meet.rtt"), secondary: true, cell: (p) => (p.report ? t("meet.ms", { n: p.report.rttMs }) : none) },
      { key: "loss", header: t("meet.loss"), secondary: true, cell: (p) => (p.report ? t("meet.pct", { n: Math.round(p.report.lossPct * 10) / 10 }) : none) },
      { key: "video", header: t("meet.video"), secondary: true, cell: video },
      { key: "cause", header: t("meet.cause"), cell: cause },
    ]} />
  );
}

function Events({ events, servers }: { events: MeetingEvent[]; servers: Server[] }) {
  const { t, format } = useI18n();
  const modeName = useModeName();
  const text = (e: MeetingEvent) => {
    const d = e.data ?? {}, name = e.name ?? "", s = (k: string) => String(d[k] ?? "");
    switch (e.kind) {
      case "mode": return s("mode") === "sfu" ? t("meet.ev.toServer", { name: serverName(servers, s("server"), t("meet.builtinServer")) || t("meet.server") }) : s("mode") === "host" ? t("meet.ev.toHost", { name }) : s("mode") === "direct" ? t("meet.ev.toDirect") : modeName("none");
      case "quality": return s("quality") === "poor" || s("quality") === "lost" ? t("meet.ev.poor", { name }) : t("meet.ev.better", { name });
      case "admitted": return t("meet.ev.admitted", { name, by: s("by") });
      case "feature": return t(`meet.ev.feature_${s("feature")}`);
      case "watch_started": return t("meet.ev.watch_started", { name });
      case "watch_ended": return t("meet.ev.watch_ended", { name });
      default: { const key = `meet.ev.${e.kind}`, v = t(key, { name }); return v === key ? e.kind : v; }
    }
  };
  if (events.length === 0) return <p className="text-small text-muted">{t("meet.noEvents")}</p>;
  return (
    <ol className="flex max-h-420 flex-col gap-14 overflow-y-auto text-small">
      {events.map((e, i) => <li key={i} className="grid grid-cols-[44px_minmax(0,1fr)] gap-10"><time dateTime={e.at} className="font-medium text-muted">{format.time(e.at)}</time><span>{text(e)}</span></li>)}
    </ol>
  );
}

function Ask({ meeting, supervision, onClose }: { meeting: LiveMeeting; supervision: Supervision; onClose: () => void }) {
  const { t } = useI18n();
  const minutes = useMinutes();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [reason, setReason] = useState("");
  return (
    <Dialog icon="eye" title={t("meet.sup.askTitle", { title: meeting.title })} description={t("meet.sup.askHint", { count: meeting.people })} onClose={onClose}
      onSubmit={() => void run(() => api.post(`/meet/live/${meeting.meetingId}/watches`, { reason }), t("meet.sup.asked")).then((ok) => ok && onClose())}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy} disabled={!reason.trim()}>{t("meet.sup.ask")}</Button></>}>
      {failure}
      <Field label={t("meet.sup.reason")} error={fieldError("reason")}><TextArea autoFocus rows={2} maxLength={500} value={reason} onChange={(e) => { touch("reason"); setReason(e.target.value); }} /></Field>
      <DataList rows={[[t("meet.sup.approver"), t("meet.sup.anyApprover")], [t("meet.sup.length"), t("meet.sup.upTo", { time: minutes(supervision.settings.minutes) })]]} />
      <p className="text-caption text-muted">{t("meet.sup.logged")}</p>
    </Dialog>
  );
}
