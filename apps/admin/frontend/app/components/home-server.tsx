import { useEffect, useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { ButtonLink, Card, MoreLink, Progress } from "@riwaq/ui";
import { api, type BackupsView, type Health, type UpdatesView } from "../lib/api";
import { BackupState, useBackupMay } from "./backup-parts";
import { useWhole } from "./monitoring-parts";
import { useUpdatesMay } from "./updates-parts";

/** Read after the page has opened, so that an Agent that is slow to answer doesn't hold it up, and only by somebody who
 *  may: a refused request would be written to the audit log. */
function useRead<T>(path: string, allowed: boolean) {
  const [v, setV] = useState<T | "failed" | null>(null);
  useEffect(() => {
    if (!allowed) return;
    const stop = new AbortController();
    api.get<T>(path, undefined, stop.signal).then(setV, () => { if (!stop.signal.aborted) setV("failed"); });
    return () => stop.abort();
  }, [path, allowed]);
  return v;
}

/** An update that can be installed. Nothing at all while there is none. */
export function UpdateReady() {
  const { t } = useI18n();
  const v = useRead<UpdatesView>("/updates", useUpdatesMay()("view"));
  if (!v || v === "failed" || !v.latest || v.running) return null;
  return (
    <section className="mb-16 flex flex-wrap items-center justify-between gap-16 rounded-lg bg-lav p-24">
      <h2 className="text-section">{t("home.updateReady", { version: v.latest.version })}</h2>
      <ButtonLink icon="arrow-up" to="/updates">{t("home.reviewUpdate")}</ButtonLink>
    </section>
  );
}

export function LastBackup() {
  const { t, format } = useI18n();
  const may = useBackupMay()("view");
  const v = useRead<BackupsView>("/backups", may);
  if (!may || !v) return null;
  const last = v === "failed" ? undefined : v.backups[0];
  return (
    <Card title={t("backup.last")} action={last && v !== "failed" && <BackupState b={last} second={Boolean(v.settings?.second)} />}>
      {v === "failed" || v.agent.state !== "connected" ? <p className="text-small text-muted">{t("home.noAgent")}</p>
        : last ? <p className="flex flex-wrap items-baseline gap-8"><span className="text-number-md">{format.dateTime(last.created)}</span><span className="text-small text-muted">{format.bytes(last.size)}</span></p>
          : <p className="text-small text-muted">{t("backup.none")}</p>}
      <div className="mt-16"><MoreLink to="/backup">{t("backup.title")}</MoreLink></div>
    </Card>
  );
}

export function ServerUse() {
  const { t, format } = useI18n();
  const may = useWhole()("monitoring");
  const v = useRead<Health>("/monitoring/health", may);
  if (!may || !v) return null;
  const r = v === "failed" ? null : v.resources;
  const used = (x: { totalBytes: number; availableBytes: number } | null | undefined) => (x && x.totalBytes > 0 ? ((x.totalBytes - x.availableBytes) / x.totalBytes) * 100 : null);
  const rows = [
    { label: t("monitor.cpu"), share: r?.cpu ? r.cpu.usedPercent : null },
    { label: t("monitor.memory"), share: used(r?.memory) },
    { label: t("monitor.disk"), share: used(r?.disk) },
  ];
  return (
    <Card title={t("home.server")}>
      {!r ? <p className="text-small text-muted">{t("home.noAgent")}</p> : (
        <ul className="flex flex-col gap-14">
          {rows.map((x) => (
            <li key={x.label}>
              <p className="mb-6 flex justify-between gap-12"><span>{x.label}</span><span className="text-small text-muted">{x.share === null ? t("center.notMeasured") : format.percent(x.share / 100)}</span></p>
              {x.share !== null && <Progress value={x.share} label={x.label} />}
            </li>
          ))}
        </ul>
      )}
      <div className="mt-16"><MoreLink to="/monitoring">{t("nav.monitoring")}</MoreLink></div>
    </Card>
  );
}
