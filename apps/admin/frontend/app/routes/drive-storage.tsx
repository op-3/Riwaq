import { useI18n } from "@riwaq/i18n";
import { Badge, Card, DataList, IconTile } from "@riwaq/ui";
import { DriveTop, loadReport, Measured, NoReport } from "../components/drive-parts";
import type { Route } from "./+types/drive-storage";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return loadReport(request.signal);
}

export default function DriveStorage({ loaderData: { report: r, problem } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const head = (<><title>{`${t("drive.tabs.storage")} · Riwaq Admin`}</title><DriveTop /></>);
  if (!r) return (<>{head}<NoReport problem={problem} /></>);
  const s = r.storage;
  const parts = [
    { label: t("drive.current"), bytes: r.currentBytes }, { label: t("drive.inTrash"), bytes: r.trashBytes }, { label: t("drive.earlier"), bytes: r.versionBytes },
    { label: t("drive.previews"), bytes: r.previewBytes }, { label: t("drive.reserved"), bytes: r.reservedBytes },
  ];
  return (
    <>
      {head}
      <div className="grid items-start gap-16 lg:grid-cols-2">
        <Card>
          <div className="mb-20 flex items-start gap-14">
            <IconTile icon="server" size={48} />
            <div className="min-w-0 flex-1"><h2 className="text-card">{t("drive.main")}</h2><p dir="ltr" className="truncate text-small text-muted rtl:text-right">{s.host}</p></div>
            {s.reachable ? <Badge tone="ok">{t("drive.inUse")}</Badge> : <Badge tone="bad">{t("drive.notAnswering")}</Badge>}
          </div>
          <DataList rows={[
            [t("drive.type"), t("drive.typeValue")],
            [t("drive.address"), <bdi dir="ltr">{s.host}</bdi>],
            [t("drive.bucket"), <bdi dir="ltr">{s.bucket}</bdi>],
            [t("drive.answers"), s.reachable ? t("drive.ms", { count: format.number(s.pingMs) }) : t("drive.notAnswering")],
          ]} />
          <p className="mt-16 text-small text-muted">{t("drive.keysHint")}</p>
        </Card>
        <Card title={t("drive.breakdown")}>
          <DataList rows={parts.map((p) => [p.label, format.bytes(p.bytes)])} />
        </Card>
      </div>
      <Measured at={r.at} />
    </>
  );
}
