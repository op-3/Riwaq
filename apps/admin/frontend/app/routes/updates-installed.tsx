import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Card, Table } from "@riwaq/ui";
import { Stale } from "../components/monitoring-parts";
import { loadUpdates, UpdatesNotices, UpdatesTop, useComponentName } from "../components/updates-parts";
import type { Route } from "./+types/updates-installed";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return loadUpdates(request.signal);
}

type Row = { id: string; installed: string; latest: string };

export default function UpdatesInstalled({ loaderData: { data: v, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const name = useComponentName();
  const next = new Map((v.latest?.changes ?? []).map((c) => [c.component, c.to]));
  const rows: Row[] = Object.entries(v.installed?.components ?? {}).sort(([a], [b]) => a.localeCompare(b))
    .map(([id, c]) => ({ id, installed: c.version, latest: next.get(id) ?? c.version }));
  return (
    <>
      <title>{`${t("updates.tabs.installed")} · Riwaq Admin`}</title>
      <UpdatesTop />
      <Stale stale={stale} />
      <div className="flex flex-col gap-16">
        <UpdatesNotices v={v} />
        {v.installed && (
          <Card>
            <p className="text-body"><bdi>{t("updates.riwaq", { version: v.installed.version })}</bdi> · {t(`updates.channels.${v.installed.channel}`)}</p>
            <p className="text-small text-muted">{t("updates.publishedOn", { date: format.date(v.installed.published) })} · <bdi dir="ltr" className="font-mono">{v.installed.commit.slice(0, 12)}</bdi></p>
          </Card>
        )}
        {!v.installed ? <Alert tone="info" title={t("updates.noRelease")}>{t("updates.noReleaseHint")}</Alert> : (
          <Table<Row, string> label={t("updates.tabs.installed")} rows={rows} rowKey={(r) => r.id} columns={[
            { key: "name", header: t("updates.component"), cell: (r) => <span className="font-medium">{name(r.id)}</span> },
            { key: "installed", header: t("updates.installedCol"), cell: (r) => <bdi dir="ltr" className="tabular-nums">{r.installed}</bdi> },
            { key: "latest", header: t("updates.latestCol"), cell: (r) => <bdi dir="ltr" className="tabular-nums">{r.latest}</bdi> },
            { key: "state", header: t("updates.stateCol"), cell: (r) => r.latest !== r.installed ? <Badge tone="info">{t("updates.newer")}</Badge> : <Badge tone="ok">{t("updates.current")}</Badge> },
          ]} />
        )}
      </div>
    </>
  );
}
