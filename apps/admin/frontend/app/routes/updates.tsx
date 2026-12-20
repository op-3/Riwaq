import done from "@riwaq/assets/illustrations/update-complete.svg";
import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, Card, DataList, Dialog, Field, Icon, IconTile, StateMessage, TextInput, type IconName } from "@riwaq/ui";
import { Stale, useRefresh } from "../components/monitoring-parts";
import { ConfirmUpdate, loadUpdates, notesOf, UpdatesNotices, UpdatesTop, useComponentName, useUpdatesMay } from "../components/updates-parts";
import { api, type Release, type UpdatesView } from "../lib/api";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/updates";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return loadUpdates(request.signal);
}

const NOTE_ICON: Record<string, IconName> = { feature: "star", fix: "wrench", security: "lock" };

export default function Updates({ loaderData: { data: v, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const may = useUpdatesMay();
  const check = useAction();
  useRefresh(v.running ? 3000 : 60_000);
  const checked = v.check.at ? t("updates.checkedAt", { when: format.when(v.check.at) }) : t("updates.neverChecked");
  const actions = may("change") && v.configured && (
    <span className="flex items-center gap-12">
      <span className="text-small text-muted max-md:hidden">{checked}</span>
      <Button kind="secondary" icon="refresh-cw" loading={check.busy} onClick={() => void check.run(() => api.post("/updates/check"), "")}>{t("updates.checkAgain")}</Button>
    </span>
  );
  return (
    <>
      <title>{`${t("updates.title")} · Riwaq Admin`}</title>
      <UpdatesTop actions={actions} />
      <Stale stale={stale} />
      <div className="flex flex-col gap-16">
        <UpdatesNotices v={v} />
        <CheckState v={v} />
        {v.latest ? <Available v={v} r={v.latest} /> : v.configured && v.check.at && (
          <Card><StateMessage art={done} title={t("updates.upToDate")}>{v.installed ? t("updates.youHave", { version: v.installed.version, date: format.date(v.installed.published) }) : undefined}</StateMessage></Card>
        )}
        <Refused releases={v.releases ?? []} />
      </div>
    </>
  );
}

/** Says why no release could be found, instead of an empty page that looks up to date. */
function CheckState({ v }: { v: UpdatesView }) {
  const { t, format } = useI18n();
  if (!v.configured) return <Alert tone="info" title={t("updates.unconfigured")}>{t("updates.unconfiguredHint")}</Alert>;
  switch (v.check.state) {
    case "offline": return <Alert tone="warn" title={t("updates.offline")}>{t("updates.offlineHint")}</Alert>;
    case "rate_limited": return <Alert tone="warn" title={t("updates.limited")}>{v.check.retryAfter ? t("updates.limitedUntil", { time: format.dateTime(v.check.retryAfter) }) : null}</Alert>;
    case "off": return <Alert tone="info" title={t("updates.lookOff")}>{t("updates.lookOffHint")}</Alert>;
    case "failed": return <Alert tone="warn" title={t("updates.checkFailed")}>{t("updates.checkFailedHint")}</Alert>;
    default: return null;
  }
}

/** Releases found but refused: never offered for installation, but not hidden either. */
function Refused({ releases }: { releases: Release[] }) {
  const { t } = useI18n();
  const bad = releases.filter((r) => r.problem === "unsigned" || r.problem === "not_authentic");
  return bad.map((r) => <Alert key={r.version} tone="bad" title={t("updates.refused", { version: r.version })}>{t(`updates.problems.${r.problem}`)}</Alert>);
}

function Available({ v, r }: { v: UpdatesView; r: Release }) {
  const { t, format, lang } = useI18n();
  const may = useUpdatesMay();
  const name = useComponentName();
  const [asking, setAsking] = useState(false);
  const [planning, setPlanning] = useState(false);
  const cancel = useAction();
  const ready = may("change") && v.agent.state === "connected" && !v.running && !r.problem;
  const notes = notesOf(r, lang);
  const req = r.requirements;
  return (
    <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1.8fr)_minmax(0,1fr)]">
      <div className="flex flex-col gap-16">
        <section className="rounded-lg bg-lav p-28">
          <div className="flex flex-wrap gap-8">
            <Badge tone="dark">{t(`updates.channels.${r.channel}`)}</Badge>
            {r.problem && <Badge tone="warn">{t(`updates.problems.${r.problem}`)}</Badge>}
          </div>
          <h2 className="mt-12 text-display"><bdi>{t("updates.riwaq", { version: r.version })}</bdi></h2>
          {v.installed && <p className="mt-4 text-body">{t("updates.youHave", { version: v.installed.version, date: format.date(v.installed.published) })}</p>}
          {v.planned && v.planned.version === r.version && (
            <p className="mt-8 flex items-center gap-8 text-small"><Icon name="calendar" size={16} />{t("updates.plannedFor", { time: format.dateTime(v.planned.at) })}
              {may("change") && <button type="button" className="font-medium underline" disabled={cancel.busy} onClick={() => void cancel.run(() => api.post("/updates/plan", { version: "", at: new Date().toISOString() }), t("updates.planCancelled"))}>{t("updates.cancelPlan")}</button>}
            </p>
          )}
          {ready && (
            <div className="mt-20 flex flex-wrap gap-10">
              <Button icon="arrow-up" onClick={() => setAsking(true)}>{t("updates.updateNow")}</Button>
              <Button kind="secondary" icon="calendar" onClick={() => setPlanning(true)}>{t("updates.schedule")}</Button>
            </div>
          )}
        </section>
        <Card title={t("updates.whatsNew")}>
          {notes.length === 0 ? <p className="text-small text-muted">{t("updates.noNotes")}</p> : (
            <ul className="flex flex-col gap-16">
              {notes.map((n, i) => (
                <li key={i} className="flex items-start gap-14">
                  <IconTile icon={NOTE_ICON[n.kind ?? ""] ?? "package"} size={40} />
                  <div className="min-w-0"><p className="text-body font-medium"><bdi>{n.title}</bdi></p>{n.detail && <p className="text-small text-muted"><bdi>{n.detail}</bdi></p>}</div>
                </li>
              ))}
            </ul>
          )}
        </Card>
      </div>
      <div className="flex flex-col gap-16">
        <Card title={t("updates.expect")}>
          <DataList rows={[
            [t("updates.download"), r.download > 0 ? format.bytes(r.download) : t("updates.nothingToDownload")],
            ...(req ? [
              [t("updates.takes"), t("updates.minutesRange", { n: req.duration })] as [string, string],
              [t("updates.offlineFor"), t("updates.minutesRange", { n: req.downtime })] as [string, string],
              [t("updates.needsSpace"), format.bytes(req.diskMB * 1024 * 1024)] as [string, string],
            ] : []),
            [t("updates.database"), r.migrations ? t("updates.databaseChanges") : t("updates.databaseSame")],
            [t("updates.rollBack"), t("updates.rollBackHint")],
          ]} />
        </Card>
        {(r.changes ?? []).length > 0 && (
          <Card title={t("updates.willChange")}>
            <ul className="flex flex-col gap-12">
              {r.changes!.map((c) => (
                <li key={c.component} className="flex items-center justify-between gap-12 text-small">
                  <span className="font-medium">{name(c.component)}</span>
                  <span dir="ltr" className="flex items-center gap-8 tabular-nums"><span className="text-muted">{c.from || "–"}</span><Icon name="arrow-right" size={14} /><span className="font-medium">{c.to}</span></span>
                </li>
              ))}
            </ul>
          </Card>
        )}
      </div>
      {asking && <ConfirmUpdate version={r.version} from={v.installed?.version} downtime={r.requirements?.downtime} onClose={() => setAsking(false)} />}
      {planning && <Plan r={r} onClose={() => setPlanning(false)} />}
    </div>
  );
}

/** A date and time in the reader's own clock; the server keeps the moment. */
function Plan({ r, onClose }: { r: Release; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure, fieldError } = useAction("inline");
  const [at, setAt] = useState("");
  const submit = async () => {
    if (await run(() => api.post("/updates/plan", { version: r.version, at: new Date(at).toISOString() }), t("updates.planned"))) onClose();
  };
  return (
    <Dialog icon="calendar" title={t("updates.scheduleTitle", { version: r.version })} description={t("updates.scheduleHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" disabled={!at} loading={busy}>{t("updates.schedule")}</Button></>}>
      {failure}
      <Field label={t("updates.when")} error={fieldError("at")}>
        <TextInput type="datetime-local" ltr value={at} onChange={(e) => setAt(e.target.value)} />
      </Field>
    </Dialog>
  );
}
