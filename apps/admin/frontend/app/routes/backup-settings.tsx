import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, Card, Dialog, Field, IconButton, IconTile, Progress, Select, Switch, TextInput } from "@riwaq/ui";
import { BackupNotices, BackupTop, loadBackups, useBackupMay } from "../components/backup-parts";
import { NoAgent, Stale } from "../components/monitoring-parts";
import { api, type BackupSchedule, type BackupSettings } from "../lib/api";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/backup-settings";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return loadBackups(request.signal);
}

const ZONES = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : ["UTC"];

export default function BackupSettingsPage({ loaderData: { data: v, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const may = useBackupMay()("change");
  const [s, setS] = useState<BackupSettings | null>(v.settings);
  const [editing, setEditing] = useState<BackupSchedule | "new" | null>(null);
  const [showKey, setShowKey] = useState(false);
  const { busy, run, failure } = useAction("inline");
  const changed = JSON.stringify(s) !== JSON.stringify(v.settings);
  const save = () => void run(() => api.put("/backups/settings", s), t("backup.saved"));
  const describe = useDescribe();
  if (v.agent.state !== "connected" || !s) {
    return (<><title>{`${t("backup.tabs.settings")} · Riwaq Admin`}</title><BackupTop /><Stale stale={stale} /><Card><NoAgent agent={v.agent} /></Card></>);
  }
  const keep = (k: keyof BackupSettings["keep"], value: number) => setS({ ...s, keep: { ...s.keep, [k]: value } });
  const put = (sc: BackupSchedule) => setS({ ...s, schedules: s.schedules.some((x) => x.id === sc.id) ? s.schedules.map((x) => (x.id === sc.id ? sc : x)) : [...s.schedules, sc] });
  const options = (values: number[], unit: string, zero?: string) => values.map((n) => ({ value: String(n), label: n === 0 && zero ? zero : t(unit, { count: n }) }));
  return (
    <>
      <title>{`${t("backup.tabs.settings")} · Riwaq Admin`}</title>
      <BackupTop actions={may && <Button disabled={!changed} loading={busy} onClick={save}>{t("shell.save")}</Button>} />
      <Stale stale={stale} />
      <div className="flex flex-col gap-16">
        <BackupNotices v={v} />
        {failure}
        <div className="grid items-start gap-16 lg:grid-cols-2">
          <Card title={t("backup.schedules")} action={may && s.schedules.length < 10 && <Button kind="ghost" icon="plus" onClick={() => setEditing("new")}>{t("backup.add")}</Button>}>
            {s.schedules.length === 0 ? <Alert tone="warn" title={t("backup.noSchedules")} /> : (
              <ul>
                {s.schedules.map((sc) => (
                  <li key={sc.id} className="flex items-center justify-between gap-12 border-t border-line py-14 first:border-t-0 first:pt-0 last:pb-0">
                    <div className="min-w-0">
                      <p className="text-small font-medium">{t(`backup.scopes.${sc.scope}`)}</p>
                      <p className="text-small text-muted">{describe(sc)}</p>
                    </div>
                    <span className="flex items-center gap-6">
                      {may && <IconButton icon="pencil" kind="ghost" label={t("backup.edit")} onClick={() => setEditing(sc)} />}
                      {may && <IconButton icon="trash-2" kind="ghost" label={t("backup.remove")} onClick={() => setS({ ...s, schedules: s.schedules.filter((x) => x.id !== sc.id) })} />}
                      <Switch label={describe(sc)} checked={sc.on} disabled={!may} onChange={(on) => put({ ...sc, on })} />
                    </span>
                  </li>
                ))}
              </ul>
            )}
            <Field className="mt-16" label={t("backup.timeZone")}>
              <Select disabled={!may} value={s.timeZone} onChange={(e) => setS({ ...s, timeZone: e.target.value })} options={ZONES.map((z) => ({ value: z, label: z }))} />
            </Field>
          </Card>
          <Card title={t("backup.keep")}>
            <div className="grid gap-16 md:grid-cols-2">
              <Field label={t("backup.keepDaily")}><Select disabled={!may} value={String(s.keep.daily)} onChange={(e) => keep("daily", +e.target.value)} options={options([7, 14, 30, 60, 90], "backup.days")} /></Field>
              <Field label={t("backup.keepWeekly")}><Select disabled={!may} value={String(s.keep.weekly)} onChange={(e) => keep("weekly", +e.target.value)} options={options([0, 4, 8, 12, 26, 52], "backup.weeks", t("backup.none2"))} /></Field>
              <Field label={t("backup.keepMonthly")}><Select disabled={!may} value={String(s.keep.monthly)} onChange={(e) => keep("monthly", +e.target.value)} options={options([0, 6, 12, 24, 60], "backup.months", t("backup.none2"))} /></Field>
              <Field label={t("backup.keepManual")}><Select disabled={!may} value={String(s.keep.manual)} onChange={(e) => keep("manual", +e.target.value)} options={options([0, 30, 90, 365], "backup.days", t("backup.untilDeleted"))} /></Field>
            </div>
            <p className="mt-14 text-small text-muted">{t("backup.keepHint")}</p>
          </Card>
        </div>
        <Card title={t("backup.destinationsTitle")}>
          <ul>
            {v.destinations.map((d) => (
              <li key={d.id} className="grid items-center gap-12 border-t border-line py-14 first:border-t-0 first:pt-0 last:pb-0 md:grid-cols-[minmax(0,2fr)_minmax(0,1.4fr)_auto_auto]">
                <span className="flex min-w-0 items-center gap-12">
                  <IconTile icon={d.id === "local" ? "server" : "hard-drive"} size={40} />
                  <span className="min-w-0"><span className="block text-small font-medium">{t(`backup.destinations.${d.id}`)}</span><span dir="ltr" className="block truncate font-mono text-caption text-muted">{d.path}</span></span>
                </span>
                <span className="text-small">
                  {d.space ? <>{t("backup.spaceOf", { free: format.bytes(d.space.free), total: format.bytes(d.space.total) })}<Progress className="mt-6" value={(1 - d.space.free / d.space.total) * 100} label={t("backup.spaceUsed")} /></> : <span className="text-muted">{t(`backup.reasons.${d.reason ?? "missing"}`)}</span>}
                </span>
                <Badge tone={d.ready ? "ok" : d.id === "second" && !s.second ? "neutral" : "warn"}>{d.ready ? t("backup.encryptedYes") : t(`backup.reasons.${d.reason ?? "missing"}`)}</Badge>
                {d.id === "second" ? <Switch label={t("backup.useSecond")} checked={s.second} disabled={!may} onChange={(on) => setS({ ...s, second: on })} /> : <span />}
              </li>
            ))}
          </ul>
          <p className="mt-14 text-small text-muted">{t("backup.secondHint")}</p>
        </Card>
        <Card title={t("backup.keyTitle")}>
          <p className="text-small text-muted">{t("backup.keyHint")}</p>
          <p className="mt-8 text-small">{t("backup.keyId")} <bdi dir="ltr" className="font-mono">{v.keyId || "–"}</bdi></p>
          {may && v.keyId && <Button className="mt-14" kind="secondary" icon="key-round" onClick={() => setShowKey(true)}>{t("backup.showKey")}</Button>}
        </Card>
      </div>
      {editing && <ScheduleDialog schedule={editing === "new" ? null : editing} taken={s.schedules.map((x) => x.id)} onSave={(sc) => { put(sc); setEditing(null); }} onClose={() => setEditing(null)} />}
      {showKey && <RecoveryKey onClose={() => setShowKey(false)} />}
    </>
  );
}

function useDescribe() {
  const { t } = useI18n();
  return (sc: BackupSchedule) => {
    switch (sc.every) {
      case "hours": return t("backup.everyHours", { count: sc.hours ?? 1 });
      case "day": return t("backup.everyDay", { at: sc.at ?? "" });
      case "week": return t("backup.everyWeek", { day: t(`updates.days.${sc.weekday ?? 0}`), at: sc.at ?? "" });
      default: return t("backup.everyMonth", { day: t(`updates.days.${sc.weekday ?? 0}`), at: sc.at ?? "" });
    }
  };
}

function ScheduleDialog({ schedule, taken, onSave, onClose }: { schedule: BackupSchedule | null; taken: string[]; onSave: (s: BackupSchedule) => void; onClose: () => void }) {
  const { t } = useI18n();
  const [sc, setSc] = useState<BackupSchedule>(schedule ?? { id: "", scope: "database", every: "hours", hours: 4, on: true });
  const id = schedule?.id ?? (() => { for (let i = 1; ; i++) { const c = `schedule-${i}`; if (!taken.includes(c)) return c; } })();
  const submit = () => {
    const out: BackupSchedule = { id, scope: sc.scope, every: sc.every, on: sc.on };
    if (sc.every === "hours") out.hours = sc.hours ?? 4;
    else { out.at = sc.at || "02:00"; if (sc.every !== "day") out.weekday = sc.weekday ?? 0; }
    onSave(out);
  };
  return (
    <Dialog icon="calendar" title={schedule ? t("backup.editSchedule") : t("backup.addSchedule")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit">{t("backup.apply")}</Button></>}>
      <Field label={t("backup.what")}><Select value={sc.scope} onChange={(e) => setSc({ ...sc, scope: e.target.value as BackupSchedule["scope"] })} options={[{ value: "everything", label: t("backup.scopes.everything") }, { value: "database", label: t("backup.scopes.database") }]} /></Field>
      <Field label={t("backup.howOften")}>
        <Select value={sc.every} onChange={(e) => setSc({ ...sc, every: e.target.value as BackupSchedule["every"] })}
          options={(["hours", "day", "week", "month"] as const).map((v) => ({ value: v, label: t(`backup.every.${v}`) }))} />
      </Field>
      {sc.every === "hours" ? (
        <Field label={t("backup.hoursApart")}><Select value={String(sc.hours ?? 4)} onChange={(e) => setSc({ ...sc, hours: +e.target.value })} options={[1, 2, 3, 4, 6, 8, 12, 24].map((n) => ({ value: String(n), label: t("backup.everyHours", { count: n }) }))} /></Field>
      ) : (
        <>
          {sc.every !== "day" && <Field label={sc.every === "week" ? t("backup.weekday") : t("backup.firstWeekday")}><Select value={String(sc.weekday ?? 0)} onChange={(e) => setSc({ ...sc, weekday: +e.target.value })} options={[0, 1, 2, 3, 4, 5, 6].map((d) => ({ value: String(d), label: t(`updates.days.${d}`) }))} /></Field>}
          <Field label={t("backup.atTime")}><TextInput type="time" ltr value={sc.at ?? "02:00"} onChange={(e) => setSc({ ...sc, at: e.target.value })} /></Field>
        </>
      )}
    </Dialog>
  );
}

/** The key that decrypts every backup. Shown on request only, and the request is recorded. */
function RecoveryKey({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const [key, setKey] = useState("");
  return (
    <Dialog icon="key-round" tone="warn" width={560} title={t("backup.keyTitle")} description={t("backup.keyWarn")} onClose={onClose}
      footer={key ? <Button onClick={onClose}>{t("backup.keySaved")}</Button> : <><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button loading={busy} onClick={() => void run(async () => setKey((await api.post<{ key: string }>("/backups/key")).key), "")}>{t("backup.showKey")}</Button></>}>
      {failure}
      {key && <p dir="ltr" className="break-all rounded-md bg-canvas p-12 font-mono text-small select-all">{key}</p>}
    </Dialog>
  );
}
