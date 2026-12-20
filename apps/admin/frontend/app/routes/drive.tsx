import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { AreaChart, Avatar, Card, Icon, Progress, Segmented, StatTile, StateMessage, Table, TwoLine } from "@riwaq/ui";
import { DriveTop, loadReport, Measured, NoReport, UsedOf } from "../components/drive-parts";
import type { Route } from "./+types/drive";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return loadReport(request.signal);
}

const DAY = 86_400_000;

export default function DriveOverview({ loaderData: { report: r, problem } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const [most, setMost] = useState<"people" | "drives">("people");
  if (!r) return (<><title>{`${t("drive.title")} · Riwaq Admin`}</title><DriveTop /><NoReport problem={problem} /></>);
  const stored = r.currentBytes + r.trashBytes + r.versionBytes;
  const top = Math.max(1, ...r.byType.map((b) => b.bytes));
  return (
    <>
      <title>{`${t("drive.title")} · Riwaq Admin`}</title>
      <DriveTop />
      <div className="flex flex-col gap-16">
        <div className="grid items-stretch gap-16 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
          <Card title={t("drive.growth")}>
            <p className="flex flex-wrap items-baseline gap-12"><span className="text-number">{format.bytes(stored)}</span><span className="text-small text-muted">{t("drive.stored")}</span></p>
            {r.growth.length >= 2
              ? <div className="mt-16"><AreaChart label={t("drive.growth")} stepMs={DAY} height={160} points={r.growth.map((d) => ({ at: Date.parse(d.day), value: d.bytes }))} /></div>
              : <p className="mt-16 text-small text-muted">{t("drive.growthFew")}</p>}
          </Card>
          <Card title={t("drive.byType")}>
            {r.byType.length === 0 ? <p className="text-small text-muted">{t("drive.nothing")}</p> : (
              <ul className="flex flex-col gap-14">
                {r.byType.map((b) => (
                  <li key={b.type}>
                    <p className="flex justify-between gap-12 text-small"><span>{t(`drive.types.${b.type}`)}</span><span className="font-medium">{format.bytes(b.bytes)}</span></p>
                    <Progress className="mt-6" tone="lav" label={t(`drive.types.${b.type}`)} value={(b.bytes / top) * 100} />
                  </li>
                ))}
              </ul>
            )}
          </Card>
        </div>
        <div className="grid gap-16 md:grid-cols-2 lg:grid-cols-4">
          <StatTile label={t("drive.files")} value={format.number(r.files)} note={t("drive.filesAdded", { count: format.number(r.filesAdded30) })} />
          <StatTile label={t("drive.links")} value={format.number(r.outsideLinks)} note={t("drive.linksNoEnd", { count: format.number(r.linksWithoutEnd) })} />
          <StatTile label={t("drive.openTime")} value={<span className="text-muted">{t("drive.notMeasured")}</span>} note={t("drive.notMeasuredHint")} />
          <StatTile label={t("drive.failedUploads")} value={<span className="text-muted">{t("drive.notMeasured")}</span>} note={t("drive.notMeasuredHint")} />
        </div>
        <Card title={t("drive.most")} action={<Segmented label={t("drive.most")} value={most} onChange={setMost} options={[{ value: "people", label: t("drive.people") }, { value: "drives", label: t("drive.drives") }]} />}>
          {most === "people" ? (
            <Table label={t("drive.people")} rows={r.people.slice(0, 10)} rowKey={(p) => p.id} empty={<StateMessage art={emptyList} title={t("drive.nothing")} />} columns={[
              { key: "who", header: t("drive.person"), cell: (p) => <TwoLine title={p.name} lead={<Avatar name={p.name} size={34} />} /> },
              { key: "used", header: t("drive.used"), className: "w-[40%]", cell: (p) => <UsedOf used={p.usedBytes} quota={p.quotaBytes} label={p.name} /> },
            ]} />
          ) : (
            <Table label={t("drive.drives")} rows={r.drives.slice(0, 10)} rowKey={(d) => d.id} empty={<StateMessage art={emptyList} title={t("drive.noDrives")} />} columns={[
              { key: "drive", header: t("drive.drive"), cell: (d) => <TwoLine title={d.name} lead={<Icon name="folder" size={24} className="text-violet" />} /> },
              { key: "used", header: t("drive.used"), className: "w-[40%]", cell: (d) => <UsedOf used={d.usedBytes} quota={d.quotaBytes} label={d.name} /> },
            ]} />
          )}
        </Card>
      </div>
      <Measured at={r.at} />
    </>
  );
}
