import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, AvatarStack, Badge, Icon, StateMessage, Table, TwoLine } from "@riwaq/ui";
import { DriveTop, loadReport, Measured, NoReport, UsedOf } from "../components/drive-parts";
import { Search } from "../components/people-parts";
import { fold } from "../lib/departments";
import type { Route } from "./+types/drive-shared";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return loadReport(request.signal);
}

export default function DriveShared({ loaderData: { report: r, problem } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const [q, setQ] = useState("");
  const head = (<><title>{`${t("drive.tabs.shared")} · Riwaq Admin`}</title><DriveTop /></>);
  if (!r) return (<>{head}<NoReport problem={problem} /></>);
  const rows = q.trim() ? r.drives.filter((d) => fold(d.name).includes(fold(q.trim()))) : r.drives;
  return (
    <>
      {head}
      <div className="mb-18 flex flex-wrap gap-8"><Search label={t("drive.find")} value={q} onChange={setQ} /></div>
      <Table label={t("drive.tabs.shared")} rows={rows} rowKey={(d) => d.id} empty={<StateMessage art={emptyList} title={r.drives.length ? t("drive.noMatch") : t("drive.noDrives")} />} columns={[
        { key: "drive", header: t("drive.drive"), cell: (d) => <TwoLine title={d.name} sub={format.date(d.createdAt)} lead={<Icon name="folder" size={24} className="text-violet" />} /> },
        { key: "managers", header: t("drive.managers"), secondary: true, cell: (d) => <span title={d.managers.map((m) => m.name).join(", ")}><AvatarStack people={d.managers} /></span> },
        { key: "members", header: t("drive.members"), secondary: true, cell: (d) => format.number(d.members) },
        { key: "used", header: t("drive.used"), className: "md:w-[26%]", cell: (d) => <UsedOf used={d.usedBytes} quota={d.quotaBytes} label={d.name} /> },
        { key: "outside", header: t("drive.outside"), cell: (d) => (d.outsideLinks ? <Badge tone="warn">{t("drive.outsideLinks", { count: d.outsideLinks })}</Badge> : <Badge>{t("drive.noOutside")}</Badge>) },
      ]} />
      <div className="mt-16"><Alert tone="info" title={t("drive.contents")}>{t("drive.contentsHint")}</Alert></div>
      <Measured at={r.at} />
    </>
  );
}
