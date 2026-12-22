import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, ButtonLink, Dialog, FilterSelect, Menu, StatTile, StateMessage, Table, type MenuItem, type Tone } from "@riwaq/ui";
import { loadDepartments, MeetProblem, MeetTop, useMayMeet } from "../components/meet-parts";
import { useRefresh } from "../components/monitoring-parts";
import { Search, useNames } from "../components/people-parts";
import { api, type Department } from "../lib/api";
import { fromMeet, type MeetSettings, type Overview, type Recording, type RecordingTotals } from "../lib/meet";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/meet-recordings";

export async function clientLoader({ request: { signal } }: Route.ClientLoaderArgs) {
  const [loaded, departments] = await Promise.all([
    fromMeet(async () => {
      const [list, settings, overview] = await Promise.all([
        api.get<{ items: Recording[]; totals: RecordingTotals }>("/meet/recordings", undefined, signal), api.get<MeetSettings>("/meet/settings", undefined, signal), api.get<Overview>("/meet/overview", undefined, signal),
      ]);
      return { ...list, months: settings.policy.recordingMonths, services: overview.services };
    }),
    loadDepartments(signal),
  ]);
  return { loaded, departments };
}

type State = "ready" | "partial" | "busy" | "failed" | "gone";
const TONE: Record<State, Tone> = { ready: "ok", partial: "warn", busy: "warn", failed: "bad", gone: "neutral" };
const stateOf = (r: Recording): State =>
  r.state === "completed" ? (r.reason === "partial" ? "partial" : "ready") : r.state === "failed" ? "failed" : r.state === "unavailable" ? "gone" : "busy";

export default function MeetRecordings({ loaderData: { loaded, departments } }: Route.ComponentProps) {
  const { t } = useI18n();
  useRefresh(30_000);
  return (
    <>
      <title>{`${t("meet.tabs.recordings")} · Riwaq Admin`}</title>
      <MeetTop title={t("meet.tabs.recordings")} />
      {loaded.data ? <List {...loaded.data} departments={departments} /> : <MeetProblem problem={loaded.problem} />}
    </>
  );
}

function List({ items, totals, months, services, departments }: { items: Recording[]; totals: RecordingTotals; months: number; services: Overview["services"]; departments: Department[] }) {
  const { t, format } = useI18n();
  const may = useMayMeet(), names = useNames();
  const [search, setSearch] = useState(""), [state, setState] = useState(""), [remove, setRemove] = useState<Recording | null>(null);
  const { busy, run } = useAction(), removing = useAction("inline");
  const department = (id?: string) => { const d = departments.find((x) => x.id === id); return d ? names.department(d) : ""; };
  const wanted = search.trim().toLocaleLowerCase();
  const rows = items.filter((r) => (!state || stateOf(r) === state) && (!wanted || `${r.title} ${r.owner} ${department(r.departmentId)}`.toLocaleLowerCase().includes(wanted)));
  const again = items.filter((r) => r.retry).length;
  const deleted = (r: Recording) => { if (!months || r.state !== "completed") return "–"; const d = new Date(r.startedAt); d.setMonth(d.getMonth() + months); return format.date(d); };
  const none = <span className="text-muted">–</span>;
  // Drive may refuse for a reason this version has no text for.
  const why = (reason: string) => { const key = `meet.r.why_${reason}`, text = t(key); return text === key ? t("meet.r.why_drive") : text; };
  const menu = (r: Recording): MenuItem[] => [
    ...(r.retry && may("change") ? [{ label: t("meet.r.retry"), icon: "refresh-cw" as const, onSelect: () => void run(() => api.post(`/meet/recordings/${r.id}/retry`), t("meet.r.retried")) }] : []),
    ...(r.state === "completed" && may("delete") ? [{ label: t("meet.r.delete"), icon: "trash-2" as const, danger: true, onSelect: () => setRemove(r) }] : []),
  ];
  return (
    <div className="flex flex-col gap-16">
      <div className="grid gap-12 md:grid-cols-2 lg:grid-cols-4">
        <StatTile label={t("meet.tabs.recordings")} value={format.number(totals.kept)} />
        <StatTile label={t("meet.r.storage")} value={format.bytes(totals.bytes)} />
        <StatTile label={t("meet.r.retired")} value={format.number(totals.retiredThisMonth)} note={months ? t("meet.r.keptFor", { time: t("meet.months", { count: months }) }) : t("meet.p.untilDeleted")} />
        <StatTile label={t("meet.r.drive")} value={t(`meet.service.${services.drive}`)} note={totals.lastSaved && t("meet.r.lastSaved", { when: format.ago(totals.lastSaved) })} />
      </div>
      {services.recording === "off" && <Alert title={t("meet.r.off")}>{t("meet.r.offHint")}</Alert>}
      {services.recording === "down" && <Alert tone="bad" title={t("meet.r.down")}>{t("meet.r.downHint")}</Alert>}
      {again > 0 && <Alert tone="bad" title={t("meet.r.failed", { count: again })} action={may("change") && <Button kind="secondary" icon="refresh-cw" loading={busy} onClick={() => void run(() => api.post("/meet/recordings/retry"), t("meet.r.retried"))}>{t("meet.r.retryAll")}</Button>}>{t("meet.r.failedHint")}</Alert>}
      <div className="flex flex-wrap items-center gap-8">
        <Search label={t("meet.r.search")} value={search} onChange={setSearch} />
        <FilterSelect label={t("meet.state")} value={state} onChange={setState} options={[{ value: "", label: t("meet.r.allStates") }, ...(Object.keys(TONE) as State[]).map((s) => ({ value: s, label: t(`meet.r.state_${s}`) }))]} />
        <span className="ms-auto"><ButtonLink kind="secondary" icon="settings" to="/meet/policies/recording">{t("meet.r.policy")}</ButtonLink></span>
      </div>
      <Table label={t("meet.tabs.recordings")} rows={rows} rowKey={(r) => r.id} empty={<StateMessage art={noResults} title={t(items.length ? "meet.r.noMatch" : "meet.r.none")} />} columns={[
        { key: "title", header: t("meet.recordingCol"), cell: (r) => <span className="font-medium"><bdi>{r.title}</bdi>{r.part > 1 && <span className="text-muted"> · {t("meet.r.part", { n: r.part })}</span>}</span> },
        { key: "owner", header: t("meet.r.owner"), secondary: true, cell: (r) => <><bdi>{r.owner || "–"}</bdi>{department(r.departmentId) && <span className="block text-caption text-muted"><bdi>{department(r.departmentId)}</bdi></span>}</> },
        { key: "date", header: t("meet.r.date"), secondary: true, cell: (r) => <span className="whitespace-nowrap">{format.date(r.startedAt)}</span> },
        { key: "size", header: t("meet.r.size"), secondary: true, cell: (r) => (r.size ? format.bytes(r.size) : none) },
        { key: "until", header: t("meet.r.deletedOn"), secondary: true, cell: deleted },
        { key: "state", header: t("meet.state"), cell: (r) => { const s = stateOf(r); return <span className="flex flex-col items-start gap-4"><Badge tone={TONE[s]}>{t(`meet.r.state_${s}`)}</Badge>{r.reason && (s === "failed" || s === "busy" || s === "gone") && <span className="text-caption text-muted">{why(r.reason)}</span>}</span>; } },
        { key: "do", header: <span className="sr-only">{t("meet.actions")}</span>, className: "w-60", cell: (r) => { const m = menu(r); return m.length > 0 && <Menu label={t("meet.r.actionsFor", { name: r.title })} items={m} />; } },
      ]} />
      <p className="text-caption text-muted">{t("meet.r.neverSee")}</p>
      {remove && (
        <Dialog icon="trash-2" tone="bad" title={t("meet.r.deleteTitle", { title: remove.title })} description={t("meet.r.deleteHint", { name: remove.owner })} onClose={() => setRemove(null)}
          onSubmit={() => void removing.run(() => api.post(`/meet/recordings/${remove.id}/delete`), t("meet.r.deleted")).then((ok) => ok && setRemove(null))}
          footer={<><Button kind="ghost" onClick={() => setRemove(null)}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={removing.busy}>{t("meet.r.delete")}</Button></>}>{removing.failure}</Dialog>
      )}
    </div>
  );
}
