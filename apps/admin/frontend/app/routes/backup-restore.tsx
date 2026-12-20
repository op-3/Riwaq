import { useState } from "react";
import { useNavigate, useSearchParams } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Card, ChoiceCard, Field, PageTitle, Stepper, TextInput } from "@riwaq/ui";
import { BackupNotices, BackupState, loadBackups, useBackupMay } from "../components/backup-parts";
import { Header } from "../components/header";
import { requestKey, Stale } from "../components/monitoring-parts";
import { api, type Operation } from "../lib/api";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/backup-restore";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return loadBackups(request.signal);
}

/**
 * Steps 1 to 3 of the design: the point, what, and a confirmation typed by hand. Steps 4 and 5 (restore, check)
 * are the Agent's operation, followed on its own page. The Agent makes a safety backup before it changes anything.
 */
export default function BackupRestore({ loaderData: { data: v, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const may = useBackupMay();
  const navigate = useNavigate();
  const [search] = useSearchParams();
  const [step, setStep] = useState(search.get("from") ? 1 : 0);
  const [id, setId] = useState(search.get("from") ?? v.backups[0]?.id ?? "");
  const [scope, setScope] = useState<"everything" | "database">("everything");
  const [typed, setTyped] = useState("");
  const [key] = useState(requestKey);
  const { busy, run, failure } = useAction("inline");
  const b = v.backups.find((x) => x.id === id);
  const second = Boolean(v.settings?.second);
  const word = t("backup.confirmWord");
  const ready = v.agent.state === "connected" && !v.running && may("change") && may("delete");
  const start = async () => {
    let op: Operation | undefined;
    if (await run(async () => { op = await api.post<Operation>(`/backups/${id}/restore`, { scope, key }); }, "") && op) void navigate(`/backup/operations/${op.id}`);
  };
  const steps = [t("backup.steps.point"), t("backup.steps.what"), t("backup.steps.confirm"), t("backup.steps.restore"), t("backup.steps.check")];
  return (
    <>
      <title>{`${t("backup.restore")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("backup.restore")} parent={{ to: "/backup", label: t("backup.title") }} /></Header>
      <Stale stale={stale} />
      <div className="mb-16 flex flex-col gap-16"><BackupNotices v={v} />{v.running && <Alert tone="info" title={t("backup.busy")} />}</div>
      <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1fr)_minmax(0,2.6fr)]">
        <Card><Stepper steps={steps} current={step} /></Card>
        <Card>
          {!ready ? <p className="text-small text-muted">{t("backup.cannotRestore")}</p> : step === 0 ? (
            <fieldset className="flex flex-col gap-10">
              <legend className="mb-12 text-section">{t("backup.pointTitle")}</legend>
              {v.backups.length === 0 && <p className="text-small text-muted">{t("backup.none")}</p>}
              {v.backups.slice(0, 30).map((x) => (
                <ChoiceCard key={x.id} name="point" checked={x.id === id} onChange={() => setId(x.id)}
                  title={<span className="flex flex-wrap items-center gap-8">{format.dateTime(x.created)}<BackupState b={x} second={second} /></span>}
                  hint={`${t(`backup.scopes.${x.scope}`)} · ${format.bytes(x.size)} · Riwaq ${x.version}`} />
              ))}
              <div className="mt-12 flex justify-end"><Button disabled={!b} onClick={() => setStep(1)}>{t("setup.continue")}</Button></div>
            </fieldset>
          ) : step === 1 && b ? (
            <fieldset className="flex flex-col gap-12">
              <legend className="mb-12 text-section">{t("backup.whatTitle")}</legend>
              <ChoiceCard name="scope" icon="server" checked={scope === "everything"} disabled={b.scope !== "everything"} onChange={() => setScope("everything")} title={t("backup.scopes.everything")} hint={t("backup.restoreEverythingHint", { version: b.version })} />
              <ChoiceCard name="scope" icon="database" checked={scope === "database"} onChange={() => setScope("database")} title={t("backup.scopes.database")} hint={t("backup.restoreDatabaseHint")} />
              <div className="mt-12 flex justify-between"><Button kind="ghost" onClick={() => setStep(0)}>{t("setup.back")}</Button><Button onClick={() => setStep(2)}>{t("setup.continue")}</Button></div>
            </fieldset>
          ) : b && (
            <form noValidate className="flex flex-col gap-16" onSubmit={(e) => { e.preventDefault(); if (typed === word) void start(); }}>
              <h2 className="text-section">{t("backup.confirmTitle", { when: format.dateTime(b.created) })}</h2>
              {failure}
              <Alert tone="warn" title={t("backup.confirmLoss", { when: format.dateTime(b.created) })}>{t("backup.confirmDowntime")}</Alert>
              <ul className="flex flex-col gap-6 text-small">
                <li>{t("backup.confirmSafety")}</li>
                <li>{t(scope === "everything" ? "backup.confirmEverything" : "backup.confirmDatabase")}</li>
                <li>{t("backup.confirmSignOut")}</li>
              </ul>
              <Field label={t("backup.typeToConfirm", { word })}>
                <TextInput value={typed} autoComplete="off" onChange={(e) => setTyped(e.target.value)} />
              </Field>
              <div className="flex justify-between"><Button kind="ghost" onClick={() => setStep(1)}>{t("setup.back")}</Button><Button type="submit" kind="danger" disabled={typed !== word} loading={busy}>{t("backup.restoreNow")}</Button></div>
            </form>
          )}
        </Card>
      </div>
    </>
  );
}
