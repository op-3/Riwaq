import { useState } from "react";
import { useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, AreaChart, Button, Card, DataList, Dialog, Menu, Progress, type IconName, type MenuItem } from "@riwaq/ui";
import { MeetProblem, MeetTop, ServerBadge, useMayMeet, useSpeed } from "../components/meet-parts";
import { useRefresh } from "../components/monitoring-parts";
import { EditServer, ServerEvents, TestResult } from "../components/server-parts";
import { api } from "../lib/api";
import { fromMeet, type Activity, type Balancing, type Running, type Server } from "../lib/meet";
import { useAction } from "../lib/use-action";
import { LiveTable } from "./meet";
import type { Route } from "./+types/meet-server";

export function clientLoader({ params, request: { signal } }: Route.ClientLoaderArgs) {
  return fromMeet(async () => {
    const [servers, balancing, activity, live] = await Promise.all([
      api.get<{ items: Server[] }>("/meet/servers", undefined, signal), api.get<Balancing>("/meet/balancing", undefined, signal),
      api.get<Activity>(`/meet/servers/${params.id}/activity`, undefined, signal), api.get<{ items: Running[] }>("/meet/live", undefined, signal),
    ]);
    return { server: servers.items.find((s) => s.id === params.id) ?? null, groups: balancing.groups, activity, live: live.items.filter((m) => m.server === params.id) };
  });
}

type Ask = "draining" | "maintenance" | "disabled" | "remove";
const ICON: Record<Ask, IconName> = { draining: "log-out", maintenance: "wrench", disabled: "power", remove: "trash-2" };

export default function MeetServer({ loaderData: { data, problem } }: Route.ComponentProps) {
  const { t } = useI18n();
  useRefresh(10_000);
  if (!data) return (<><title>{`${t("meet.servers")} · Riwaq Admin`}</title><MeetTop title={t("meet.servers")} /><MeetProblem problem={problem} /></>);
  if (!data.server) return (<><title>{`${t("meet.servers")} · Riwaq Admin`}</title><MeetTop title={t("meet.servers")} parent={{ to: "/meet/servers", label: t("meet.tabs.servers") }} /><Alert title={t("meet.s.gone")} /></>);
  return <Details key={data.server.id} server={data.server} groups={data.groups} activity={data.activity} live={data.live} />;
}

function Details({ server: s, groups, activity, live }: { server: Server; groups: Balancing["groups"]; activity: Activity; live: Running[] }) {
  const { t, format } = useI18n();
  const may = useMayMeet(), navigate = useNavigate(), speed = useSpeed();
  const [edit, setEdit] = useState(false), [ask, setAsk] = useState<Ask | null>(null);
  const [test, setTest] = useState<{ ok: boolean; ms?: number; error?: string } | null>(null);
  const { busy, run, failure } = useAction("inline");
  const act = useAction();
  const name = s.builtin ? t("meet.builtinServer") : s.name, u = s.health?.usage;
  const state = (to: string) => api.put(`/meet/servers/${s.id}/state`, { state: to });
  const more: MenuItem[] = [
    ...(may("change") && s.state !== "disabled" ? [{ label: t("meet.s.disable"), icon: "power" as const, onSelect: () => setAsk("disabled") }] : []),
    ...(!s.builtin && may("delete") ? [{ label: t("meet.remove"), icon: "trash-2" as const, danger: true, onSelect: () => setAsk("remove") }] : []),
  ];
  const confirm = () => void run(() => (ask === "remove" ? api.delete(`/meet/servers/${s.id}`) : state(ask!)), t(`meet.s.did_${ask}`)).then((ok) => {
    if (!ok) return;
    if (ask === "remove") void navigate("/meet/servers");
    setAsk(null);
  });
  return (
    <>
      <title>{`${name} · Riwaq Admin`}</title>
      <MeetTop title={<bdi>{name}</bdi>} parent={{ to: "/meet/servers", label: t("meet.tabs.servers") }} />
      <div className="mb-16 flex flex-wrap items-center gap-10">
        <ServerBadge server={s} />
        <span className="text-small text-muted">{s.group && <><bdi>{s.group}</bdi> · </>}<bdi dir="ltr">{s.url}</bdi></span>
        <span className="ms-auto flex flex-wrap items-center gap-8">
          {may("change") && (
            <>
              <Button kind="secondary" icon="pencil" onClick={() => setEdit(true)}>{t("meet.edit")}</Button>
              <Button kind="secondary" icon="activity" loading={act.busy} onClick={() => void act.run(async () => setTest(await api.post(`/meet/servers/${s.id}/test`)), "")}>{t("meet.test")}</Button>
              {s.state === "active"
                ? <><Button kind="secondary" icon="log-out" onClick={() => setAsk("draining")}>{t("meet.s.drain")}</Button><Button kind="secondary" icon="wrench" onClick={() => setAsk("maintenance")}>{t("meet.s.maintenance")}</Button></>
                : <Button icon="play" loading={act.busy} onClick={() => void act.run(() => state("active"), t("meet.s.did_active"))}>{t("meet.s.activate")}</Button>}
            </>
          )}
          {more.length > 0 && <Menu label={t("meet.actions")} items={more} />}
        </span>
      </div>
      <div className="flex flex-col gap-12">
        {test && <TestResult test={test} />}
        {s.health && !s.health.up && s.state !== "disabled" && <Alert tone="bad" title={t("meet.s.notAnswering")}>{t("meet.s.since", { when: format.dateTime(s.health.since) })}</Alert>}
        {s.state === "draining" && <Alert tone="warn" title={t(s.rooms > 0 ? "meet.s.draining" : "meet.s.drained", { count: s.rooms })}>{t(s.rooms > 0 ? "meet.s.drainingHint" : "meet.s.drainedHint")}</Alert>}
        <div className="grid items-stretch gap-12 lg:grid-cols-2">
          <Card title={t("meet.s.load")}>
            {u ? (
              <>
                <p className="flex justify-between text-small"><span className="text-muted">{t("meet.cpu")}</span><span className="font-medium">{format.percent(u.cpuPct / 100)}</span></p>
                <Progress className="mt-6 mb-14" tone={u.cpuPct >= 80 ? "bad" : "lav"} label={t("meet.cpu")} value={u.cpuPct} />
                <DataList rows={[[t("meet.memory"), format.bytes(u.memoryBytes)], [t("meet.network"), t("meet.trafficNote", { out: speed(u.outBps), in: speed(u.inBps) })]]} />
              </>
            ) : <p className="text-small text-muted">{t("meet.s.loadNone")}</p>}
          </Card>
          <Card title={t("meet.s.people24")} action={<span className="text-caption text-muted">{t("meet.s.limit", { n: s.maxPeople })}</span>}>
            {activity.people.length >= 2 ? <AreaChart label={t("meet.s.people24")} stepMs={15 * 60_000} height={130} max={Math.max(s.maxPeople, ...activity.people.map((p) => p.people))} points={activity.people.map((p) => ({ at: Date.parse(p.at), value: p.people }))} /> : <p className="text-small text-muted">{t("meet.nothingYet")}</p>}
          </Card>
        </div>
        <Card title={t("meet.s.meetingsHere")}><LiveTable flat rows={live} /></Card>
        <Card title={t("meet.events")}><ServerEvents events={activity.events} /></Card>
      </div>
      {edit && <EditServer server={s} groups={groups} onClose={() => setEdit(false)} />}
      {ask && (
        <Dialog icon={ICON[ask]} tone={ask === "remove" ? "bad" : "lav"} width={440} title={t(`meet.s.${ask}Title`, { name })} description={t(`meet.s.${ask}Ask`, { count: s.rooms })} onClose={() => setAsk(null)} onSubmit={confirm}
          footer={<><Button kind="ghost" onClick={() => setAsk(null)}>{t("shell.cancel")}</Button><Button kind={ask === "remove" ? "danger" : "primary"} type="submit" loading={busy}>{t(`meet.s.${ask}Do`)}</Button></>}>{failure}</Dialog>
      )}
    </>
  );
}
