import empty from "@riwaq/assets/illustrations/empty-list.svg";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Badge, Card, StateMessage, Table } from "@riwaq/ui";
import { BackupNotices, BackupState, BackupTop, loadBackups } from "../components/backup-parts";
import { NoAgent, Stale, useAgentNames } from "../components/monitoring-parts";
import type { Backup } from "../lib/api";
import type { Route } from "./+types/backup-history";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return loadBackups(request.signal);
}

export default function BackupHistory({ loaderData: { data: v, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useAgentNames();
  const second = Boolean(v.settings?.second);
  return (
    <>
      <title>{`${t("backup.tabs.history")} · Riwaq Admin`}</title>
      <BackupTop />
      <Stale stale={stale} />
      <div className="flex flex-col gap-16">
        <BackupNotices v={v} />
        {v.agent.state !== "connected" ? <Card><NoAgent agent={v.agent} /></Card> : (
          <Table<Backup, string> label={t("backup.tabs.history")} rows={v.backups} rowKey={(b) => b.id}
            empty={<StateMessage art={empty} title={t("backup.none")}>{t("backup.noneHint")}</StateMessage>}
            columns={[
              { key: "when", header: t("backup.when"), cell: (b) => <Link to={`/backup/${b.id}`} className="font-medium underline">{format.dateTime(b.created)}</Link> },
              { key: "what", header: t("backup.what"), cell: (b) => t(`backup.scopes.${b.scope}`) },
              { key: "why", header: t("backup.why2"), secondary: true, cell: (b) => <Badge tone={b.reason === "manual" ? "info" : "neutral"}>{t(`backup.reasons2.${b.reason}`)}</Badge> },
              { key: "size", header: t("backup.size"), cell: (b) => format.bytes(b.size) },
              { key: "took", header: t("backup.took"), secondary: true, cell: (b) => names.took(b.created, b.ended) },
              { key: "version", header: t("backup.version"), secondary: true, cell: (b) => <bdi dir="ltr">{b.version || "–"}</bdi> },
              { key: "state", header: t("backup.state"), cell: (b) => <BackupState b={b} second={second} /> },
            ]} />
        )}
      </div>
    </>
  );
}
