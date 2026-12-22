import { useState } from "react";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Badge, Bars, Card, MoreLink, Segmented, StatTile, Table, type Tone } from "@riwaq/ui";
import { Encrypted, MeetProblem, MeetTop, QualityBars, ServerBadge, ShareBar, since, useMinutes, useModeName, useSpeed } from "../components/meet-parts";
import { useRefresh } from "../components/monitoring-parts";
import { api } from "../lib/api";
import { fromMeet, meetingQuality, type Overview, type Relay, type Running, type Server } from "../lib/meet";
import type { Route } from "./+types/meet";

export function clientLoader({ request: { signal } }: Route.ClientLoaderArgs) {
  return fromMeet(async () => {
    const [overview, servers, relays] = await Promise.all([
      api.get<Overview>("/meet/overview", undefined, signal), api.get<{ items: Server[] }>("/meet/servers", undefined, signal), api.get<{ items: Relay[] }>("/meet/relays", undefined, signal),
    ]);
    return { overview, servers: servers.items, relays: relays.items };
  });
}

const STATE: Record<string, Tone> = { ready: "ok", down: "bad", off: "neutral" };

export default function MeetOverview({ loaderData }: Route.ComponentProps) {
  const { t } = useI18n();
  useRefresh(15_000);
  return (
    <>
      <title>{`${t("meet.overview")} · Riwaq Admin`}</title>
      <MeetTop title={t("meet.overview")} />
      {loaderData.data ? <Figures {...loaderData.data} /> : <MeetProblem problem={loaderData.problem} />}
    </>
  );
}

function Figures({ overview: o, servers, relays }: { overview: Overview; servers: Server[]; relays: Relay[] }) {
  const { t, format } = useI18n();
  const minutes = useMinutes(), speed = useSpeed(), modeName = useModeName();
  const [days, setDays] = useState<"7" | "30">("30");
  const people = o.live.reduce((n, m) => n + m.people, 0), guests = o.live.reduce((n, m) => n + m.guests, 0);
  const onServers = o.live.filter((m) => m.mode === "sfu").length;
  const used = servers.flatMap((s) => (s.health?.usage ? [s.health.usage] : []));
  const out = used.reduce((n, u) => n + u.outBps, 0), into = used.reduce((n, u) => n + u.inBps, 0);
  const shown = o.days.slice(-Number(days));
  const service = (label: string, state: string) => <li key={label} className="flex min-h-48 items-center justify-between gap-12 border-b border-line text-small last:border-0"><span>{label}</span><Badge tone={STATE[state] ?? "neutral"}>{t(`meet.service.${state}`)}</Badge></li>;
  return (
    <div className="flex flex-col gap-16">
      <div className="grid gap-12 md:grid-cols-2 lg:grid-cols-5">
        <StatTile label={t("meet.now")} value={format.number(o.live.length)} note={o.live.length > 0 && t("meet.nowNote", { servers: onServers, others: o.live.length - onServers })} />
        <StatTile label={t("meet.peopleNow")} value={format.number(people)} note={guests > 0 && t("meet.guestsN", { count: guests })} />
        <StatTile label={t("meet.today")} value={format.number(o.meetingsToday)} note={o.averageMinutes !== undefined && t("meet.average", { time: minutes(o.averageMinutes) })} />
        <StatTile label={t("meet.traffic")} value={used.length ? speed(out + into) : <span className="text-muted">{t("meet.notMeasured")}</span>} note={used.length ? t("meet.trafficNote", { out: speed(out), in: speed(into) }) : t("meet.trafficHint")} />
        <StatTile label={t("meet.recStorage")} value={format.bytes(o.recordings.bytes)} note={t("meet.recordingsN", { count: o.recordings.kept })} />
      </div>
      <div className="grid items-start gap-12 lg:grid-cols-[minmax(0,2.2fr)_minmax(0,1fr)]">
        <div className="flex min-w-0 flex-col gap-12">
          <Card title={t("meet.tabs.live")} action={<MoreLink to="/meet/live">{t("meet.allLive")}</MoreLink>}>
            <LiveTable flat rows={o.live.slice(0, 5)} />
          </Card>
          <Card title={t("meet.perDay")} action={<Segmented label={t("meet.perDay")} value={days} onChange={setDays} options={[{ value: "7", label: t("meet.daysN", { count: 7 }) }, { value: "30", label: t("meet.daysN", { count: 30 }) }]} />}>
            <Bars label={t("meet.perDay")} height={100} highlight={shown.length - 1} bars={shown.map((d) => ({ label: String(Number(d.day.slice(8))), value: d.meetings }))} />
          </Card>
        </div>
        <div className="flex min-w-0 flex-col gap-12">
          <Card title={t("meet.health")} action={<MoreLink to="/meet/servers">{t("meet.tabs.servers")}</MoreLink>}>
            <ul>
              {servers.map((s) => (
                <li key={s.id} className="flex min-h-48 items-center justify-between gap-12 border-b border-line text-small">
                  <Link to={`/meet/servers/${s.id}`} className="min-w-0 truncate hover:underline"><bdi>{s.builtin ? t("meet.builtinServer") : s.name}</bdi></Link>
                  <span className="flex items-center gap-10">{s.health?.usage && <span className="text-caption text-muted">{format.percent(s.health.usage.cpuPct / 100)}</span>}<ServerBadge server={s} /></span>
                </li>
              ))}
              {servers.length === 0 && service(t("meet.tabs.servers"), "off")}
              {service(t("meet.relay"), relays.some((r) => r.enabled) ? "set" : "off")}
              {service(t("meet.recorder"), o.services.recording)}
              {service(t("meet.driveService"), o.services.drive)}
              {service(t("meet.captionsService"), o.services.captions)}
            </ul>
          </Card>
          <Card title={t("meet.connect7")}>
            <ShareBar label={t("meet.connect7")} parts={(["sfu", "direct", "host"] as const).map((m) => ({ label: modeName(m), value: o.modes[m] ?? 0 }))} />
            <p className="mt-12 text-small text-muted">{t("meet.lostN", { count: o.failures })}</p>
          </Card>
        </div>
      </div>
    </div>
  );
}

/** Meetings that are running, short on the overview. */
export function LiveTable({ rows, flat, servers, empty }: { rows: Running[]; flat?: boolean; servers?: (id: string | undefined) => string; empty?: React.ReactNode }) {
  const { t, format } = useI18n();
  const minutes = useMinutes(), modeName = useModeName();
  return (
    <Table flat={flat} label={t("meet.tabs.live")} rows={rows} rowKey={(m) => m.meetingId} empty={empty ?? <p className="py-8 text-small text-muted">{t("meet.noLive")}</p>} columns={[
      { key: "title", header: t("meet.meeting"), cell: (m) => <Link to={`/meet/live/${m.meetingId}`} className="flex min-w-0 items-center gap-8 font-medium hover:underline">{m.e2ee && <Encrypted />}<bdi className="truncate">{m.title}</bdi></Link> },
      { key: "host", header: t("meet.host"), secondary: true, cell: (m) => <bdi>{m.organizer || "–"}</bdi> },
      { key: "people", header: t("meet.people"), cell: (m) => format.number(m.people) },
      { key: "mode", header: t("meet.connection"), secondary: true, cell: (m) => modeName(m.mode) },
      ...(servers ? [{ key: "server", header: t("meet.server"), secondary: true, cell: (m: Running) => <bdi>{servers(m.server) || "–"}</bdi> }] : []),
      { key: "quality", header: t("meet.qualityTitle"), cell: (m) => <QualityBars quality={meetingQuality(m)} /> },
      ...(servers ? [{ key: "rec", header: t("meet.recordingCol"), secondary: true, cell: (m: Running) => (m.recording ? t("meet.yes") : t("meet.no")) }] : []),
      { key: "since", header: t("meet.running"), secondary: true, cell: (m) => <span className="whitespace-nowrap">{minutes(since(m.since))}</span> },
    ]} />
  );
}
