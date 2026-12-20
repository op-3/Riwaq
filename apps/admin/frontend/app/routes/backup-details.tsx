import { useState } from "react";
import { useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, ButtonLink, Card, Dialog, Icon, PageTitle, cx } from "@riwaq/ui";
import { BackupState, loadBackups, useBackupMay } from "../components/backup-parts";
import { Header } from "../components/header";
import { requestKey, Stale } from "../components/monitoring-parts";
import { api, type Backup, type Operation } from "../lib/api";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/backup-details";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return loadBackups(request.signal);
}

export default function BackupDetails({ loaderData: { data: v, stale }, params }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const may = useBackupMay();
  const [deleting, setDeleting] = useState(false);
  const b = v.backups.find((x) => x.id === params.id);
  const second = Boolean(v.settings?.second);
  if (!b) {
    return (
      <>
        <Header><PageTitle title={t("backup.notFound")} parent={{ to: "/backup/history", label: t("backup.title") }} /></Header>
        <Stale stale={stale} />
        <Alert tone="info" title={t("backup.notFoundHint")} />
      </>
    );
  }
  const rows = Object.values(b.rows ?? {}).reduce((n, tables) => n + Object.values(tables).reduce((m, c) => m + c, 0), 0);
  const tables = Object.values(b.rows ?? {}).reduce((n, tables) => n + Object.keys(tables).length, 0);
  const ready = v.agent.state === "connected" && !v.running;
  const check = (ok: boolean, label: string, value: React.ReactNode) => (
    <li className="flex items-center justify-between gap-12 border-t border-line py-14 first:border-t-0 first:pt-0 last:pb-0">
      <span className="flex items-center gap-10 text-small"><Icon name={ok ? "circle-check" : "circle-alert"} size={20} className={ok ? "text-ok" : "text-warn"} />{label}</span>
      <span className="text-small text-muted"><bdi>{value}</bdi></span>
    </li>
  );
  return (
    <>
      <title>{`${format.dateTime(b.created)} · Riwaq Admin`}</title>
      <Header><PageTitle title={format.dateTime(b.created)} parent={{ to: "/backup/history", label: t("backup.title") }} badge={<BackupState b={b} second={second} />} /></Header>
      <Stale stale={stale} />
      {ready && (
        <div className="mb-16 flex flex-wrap justify-end gap-10">
          {may("delete") && <Button kind="secondary" icon="trash-2" onClick={() => setDeleting(true)}>{t("backup.delete")}</Button>}
          {may("change") && may("delete") && <ButtonLink icon="rotate-ccw" to={`/backup/restore?from=${b.id}`}>{t("backup.restoreThis")}</ButtonLink>}
        </div>
      )}
      <div className="grid items-start gap-16 lg:grid-cols-2">
        <Card title={t("backup.contents")}>
          <ul>
            <Line title={t("backup.databases")} hint={(b.databases ?? []).join(", ")} value={t("backup.rowsIn", { rows: format.number(rows), tables: format.number(tables) })} />
            {b.scope === "everything" && <Line title={t("backup.files")} hint={t("backup.filesHint")} value={format.number(b.files)} />}
            {b.scope === "everything" && b.objects > 0 && <Line title={t("backup.objects")} hint={t("backup.objectsHint")} value={format.number(b.objects)} />}
            <Line title={t("backup.total")} hint={t("backup.encrypted", { key: b.keyId })} value={format.bytes(b.size)} />
          </ul>
        </Card>
        <Card title={t("backup.verification")}>
          <ul>
            {check(Boolean(b.verifiedAt), t("backup.readBack"), b.verifiedAt ? format.dateTime(b.verifiedAt) : t("backup.notVerified"))}
            {check(true, t("backup.consistent"), t("backup.rowsCounted", { rows: format.number(rows) }))}
            {second && check(b.copies?.second?.state === "done", t("backup.secondCopy"), b.copies?.second?.state === "done" ? t("backup.secondMatches") : b.copies?.second?.detail ?? t("backup.secondNone"))}
            {check(b.keyId === v.keyId, t("backup.keyMatches"), <span dir="ltr" className="font-mono">{b.keyId}</span>)}
          </ul>
          <p dir="ltr" className="mt-14 break-all font-mono text-caption text-muted">SHA-256 {b.sha256}</p>
        </Card>
      </div>
      {deleting && <Delete b={b} onClose={() => setDeleting(false)} />}
    </>
  );
}

function Line({ title, hint, value }: { title: string; hint?: string; value: string }) {
  return (
    <li className={cx("flex items-center justify-between gap-12 border-t border-line py-14 first:border-t-0 first:pt-0 last:pb-0")}>
      <div className="min-w-0"><p className="text-small font-medium">{title}</p>{hint && <p className="truncate text-small text-muted"><bdi>{hint}</bdi></p>}</div>
      <span className="shrink-0 text-small font-medium tabular-nums">{value}</span>
    </li>
  );
}

function Delete({ b, onClose }: { b: Backup; onClose: () => void }) {
  const { t, format } = useI18n();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  const [key] = useState(requestKey);
  const submit = async () => {
    let op: Operation | undefined;
    if (await run(async () => { op = await api.post<Operation>(`/backups/${b.id}/delete`, { key }); }, t("backup.deleted")) && op) void navigate("/backup/history");
  };
  return (
    <Dialog icon="trash-2" tone="warn" title={t("backup.deleteAsk", { when: format.dateTime(b.created) })} description={t("backup.deleteHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" kind="danger" loading={busy}>{t("backup.delete")}</Button></>}>
      {failure}
    </Dialog>
  );
}
