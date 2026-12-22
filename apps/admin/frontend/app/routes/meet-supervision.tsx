import { useState } from "react";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Avatar, Badge, Button, ButtonLink, Card, Icon, Select, SettingRow, Switch, Table, TwoLine, type Tone } from "@riwaq/ui";
import { loadDepartments, MeetTop, SaveBar, Tags, useMinutes } from "../components/meet-parts";
import { useRefresh } from "../components/monitoring-parts";
import { useNames } from "../components/people-parts";
import { Decide, startWatching, WatchActions } from "../components/watch-parts";
import { api } from "../lib/api";
import { useCan } from "../lib/me";
import type { Supervision, Watch } from "../lib/meet";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/meet-supervision";

export async function clientLoader({ request: { signal } }: Route.ClientLoaderArgs) {
  const [supervision, watches, departments] = await Promise.all([
    api.get<Supervision>("/meet/supervision", undefined, signal),
    api.get<Watch[]>("/meet/watches", undefined, signal).catch(() => [] as Watch[]), // requests are for supervisors and those who read the audit log
    loadDepartments(signal),
  ]);
  return { supervision, watches, departments };
}

const TONE: Record<Watch["state"], Tone> = { requested: "warn", approved: "info", watching: "warn", denied: "bad", cancelled: "neutral", ended: "neutral" };

export default function MeetSupervision({ loaderData: { supervision: s, watches, departments } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const can = useCan(), names = useNames(), minutes = useMinutes();
  useRefresh(10_000);
  const [v, setV] = useState(s.settings), [chosen, setChosen] = useState(s.settings.departments.length > 0);
  const [decide, setDecide] = useState<Watch | null>(null);
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const act = useAction();
  const input = { ...v, departments: chosen ? v.departments : [] };
  const changed = JSON.stringify(input) !== JSON.stringify(s.settings) || (chosen && v.departments.length === 0);
  const open = watches.filter((w) => w.mine && ["requested", "approved", "watching"].includes(w.state));
  const locked = (title: string, hint?: string) => <SettingRow title={title} hint={hint}><span className="flex items-center gap-8"><Icon name="lock" size={14} className="text-muted" /><Switch label={title} checked disabled onChange={() => undefined} /></span></SettingRow>;
  return (
    <>
      <title>{`${t("meet.sup.title")} · Riwaq Admin`}</title>
      <MeetTop title={t("meet.sup.title")} parent={{ to: "/meet/live", label: t("meet.tabs.live") }} />
      <div className="flex flex-col gap-16">
        <Alert tone="warn" title={t("meet.sup.sensitive")}>{t("meet.sup.sensitiveHint")}</Alert>
        {open.map((w) => <WatchActions key={w.id} watch={w} busy={act.busy} onStart={() => void startWatching(w.id, act.run, t("meet.sup.opened"))} onStop={() => void act.run(() => api.post(`/meet/watches/${w.id}/stop`), t("meet.sup.stopped"))} />)}
        {watches.some((w) => w.mayDecide) && (
          <Card title={t("meet.sup.toDecide")}>
            <ul>{watches.filter((w) => w.mayDecide).map((w) => <li key={w.id} className="flex flex-wrap items-center justify-between gap-12 border-b border-line py-12 first:pt-0 last:border-0 last:pb-0"><TwoLine title={t("meet.sup.asks", { name: w.requestedName, title: w.title })} sub={<bdi>{w.reason}</bdi>} lead={<Avatar name={w.requestedName} size={38} />} /><Button kind="secondary" onClick={() => setDecide(w)}>{t("meet.sup.review")}</Button></li>)}</ul>
          </Card>
        )}
        {failure}
        <Card>
          <SettingRow title={t("meet.sup.enabled")} hint={t("meet.sup.enabledHint")}><Switch label={t("meet.sup.enabled")} checked={v.enabled} disabled={!s.mayChange} onChange={(enabled) => setV({ ...v, enabled })} /></SettingRow>
          {locked(t("meet.sup.reasonRequired"))}
          <SettingRow title={t("meet.sup.longest")}><Select aria-label={t("meet.sup.longest")} className="w-180" disabled={!s.mayChange} value={String(v.minutes)} onChange={(e) => setV({ ...v, minutes: Number(e.target.value) })} options={[15, 30, 60, 120].map((n) => ({ value: String(n), label: minutes(n) }))} /></SettingRow>
          {locked(t("meet.sup.second"), t("meet.sup.secondHint"))}
          {locked(t("meet.sup.tellAll"), t("meet.sup.tellAllHint"))}
          <SettingRow title={t("meet.sup.where")} hint={t("meet.sup.whereHint")}>
            <div className="flex flex-col items-end gap-10 max-md:items-start">
              <Select aria-label={t("meet.sup.where")} className="w-240" disabled={!s.mayChange} value={chosen ? "some" : "all"} onChange={(e) => { touch("departments"); setChosen(e.target.value === "some"); }} options={[{ value: "all", label: t("meet.sup.everyMeeting") }, { value: "some", label: t("meet.sup.someDepartments") }]} />
              {chosen && <Tags icon="building-2" label={t("meet.sup.where")} add={t("meet.sup.addDepartment")} disabled={!s.mayChange} value={v.departments} onChange={(d) => { touch("departments"); setV({ ...v, departments: d }); }} options={departments.map((d) => ({ value: d.id, label: names.department(d) }))} />}
              {fieldError("departments") && <p role="alert" className="text-small text-bad">{fieldError("departments")}</p>}
            </div>
          </SettingRow>
        </Card>
        <Card title={t("meet.sup.people", { n: s.people.length })} action={s.mayChange && s.roleId && <ButtonLink kind="secondary" icon="user-plus" to={`/roles/${s.roleId}`}>{t("meet.sup.addPeople")}</ButtonLink>}>
          {s.people.length < 2 && <div className="mb-12"><Alert title={t("meet.sup.needTwo")}>{t("meet.sup.needTwoHint")}</Alert></div>}
          <ul>{s.people.map((p) => <li key={p.id} className="border-b border-line py-10 first:pt-0 last:border-0 last:pb-0"><TwoLine title={can("people", "view") ? <Link to={`/people/${p.id}`} className="hover:underline"><bdi>{p.name}</bdi></Link> : <bdi>{p.name}</bdi>} sub={names.department({ nameEn: p.departmentEn, nameAr: p.departmentAr }) || undefined} lead={<Avatar name={p.name} size={34} />} /></li>)}</ul>
        </Card>
        {watches.length > 0 && (
          <Card title={t("meet.sup.history")}>
            <Table flat label={t("meet.sup.history")} rows={watches} rowKey={(w) => w.id} columns={[
              { key: "m", header: t("meet.meeting"), cell: (w) => <TwoLine title={<bdi>{w.title}</bdi>} sub={<bdi>{w.reason}</bdi>} /> },
              { key: "by", header: t("meet.sup.askedBy"), secondary: true, cell: (w) => <bdi>{w.requestedName}</bdi> },
              { key: "dec", header: t("meet.sup.decidedBy"), secondary: true, cell: (w) => <bdi>{w.decidedName || "–"}</bdi> },
              { key: "at", header: t("audit.time"), secondary: true, cell: (w) => <span className="whitespace-nowrap text-muted">{format.dateTime(w.createdAt)}</span> },
              { key: "s", header: t("meet.state"), cell: (w) => <Badge tone={TONE[w.state]}>{t(`meet.sup.state_${w.state}`)}</Badge> },
            ]} />
          </Card>
        )}
        <SaveBar show={s.mayChange && changed} busy={busy} onReset={() => { setV(s.settings); setChosen(s.settings.departments.length > 0); }} onSave={() => void run(() => api.put("/meet/supervision", input), t("meet.sup.saved")).then((ok) => { if (ok && chosen && v.departments.length === 0) setChosen(false); })} />
      </div>
      {decide && <Decide watch={decide} onClose={() => setDecide(null)} />}
    </>
  );
}
