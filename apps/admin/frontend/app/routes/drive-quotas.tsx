import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, ButtonLink, Card, StateMessage, Table, TwoLine } from "@riwaq/ui";
import { DriveTop, loadReport, Measured, NoReport, UsedOf } from "../components/drive-parts";
import type { Page } from "@riwaq/api-client";
import { api, type Department, type Organization } from "../lib/api";
import { useCan } from "../lib/me";
import type { Route } from "./+types/drive-quotas";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const [loaded, organization, departments] = await Promise.all([
    loadReport(request.signal),
    api.get<Organization>("/organization", undefined, request.signal).catch(() => null),
    api.get<Page<Department>>("/departments", undefined, request.signal).catch(() => ({ items: [] as Department[] })),
  ]);
  return { ...loaded, organization, departments: departments.items };
}

export default function DriveQuotas({ loaderData: { report: r, problem, organization, departments } }: Route.ComponentProps) {
  const { t, format, lang } = useI18n();
  const can = useCan();
  const head = (<><title>{`${t("drive.tabs.quotas")} · Riwaq Admin`}</title><DriveTop /></>);
  if (!r) return (<>{head}<NoReport problem={problem} /></>);
  const limit = organization?.quotaBytes ?? null;
  const used = r.usedBytes + r.reservedBytes;
  const dept = (id: string) => { const d = departments.find((x) => x.id === id); return d ? (lang === "ar" ? d.nameAr : d.nameEn) : ""; };
  const rule = (p: (typeof r.people)[number]) =>
    p.rule === "group" ? t("drive.rules.group", { name: p.ruleName }) : p.rule === "department" ? t("drive.rules.department", { name: dept(p.ruleId) }) : p.rule === "person" ? t("drive.rules.person") : t("drive.rules.none");
  return (
    <>
      {head}
      <div className="flex flex-col gap-16">
        <Card title={t("drive.orgTitle")} action={can("organization", "change") && <ButtonLink kind="secondary" to="/organization">{t("drive.orgChange")}</ButtonLink>}>
          <p className="flex flex-wrap items-baseline gap-12"><span className="text-number">{format.bytes(used)}</span>
            <span className="text-small text-muted">{limit ? t("drive.orgUsed", { quota: format.bytes(limit) }) : t("drive.orgNoLimit")}</span></p>
          {limit ? (
            <>
              <div className="mt-16 flex h-10 overflow-hidden rounded-pill bg-canvas" role="img" aria-label={`${format.bytes(r.usedBytes)} / ${format.bytes(r.reservedBytes)} / ${format.bytes(limit)}`}>
                <span className="bg-lav-deep" style={{ width: `${Math.min(100, (r.usedBytes / limit) * 100)}%` }} />
                <span className="bg-lav" style={{ width: `${Math.min(100, (r.reservedBytes / limit) * 100)}%` }} />
              </div>
              <p className="mt-12 flex flex-wrap gap-16 text-small text-muted">
                <span className="flex items-center gap-6"><span className="size-8 rounded-pill bg-lav-deep" />{t("drive.legendUsed")}</span>
                <span className="flex items-center gap-6"><span className="size-8 rounded-pill bg-lav" />{t("drive.legendReserved")}</span>
              </p>
            </>
          ) : null}
        </Card>
        <Table label={t("drive.tabs.quotas")} rows={r.people} rowKey={(p) => p.id} empty={<StateMessage art={emptyList} title={t("drive.nothing")} />} columns={[
          { key: "who", header: t("drive.person"), cell: (p) => <TwoLine title={p.name} lead={<Avatar name={p.name} size={34} />} /> },
          { key: "used", header: t("drive.used"), className: "md:w-[28%]", cell: (p) => <UsedOf used={p.usedBytes} quota={p.quotaBytes} label={p.name} /> },
          { key: "quota", header: t("drive.quota"), secondary: true, cell: (p) => (p.quotaBytes ? format.bytes(p.quotaBytes) : t("drive.noLimit")) },
          { key: "rule", header: t("drive.rule"), secondary: true, cell: (p) => <span className="text-muted"><bdi>{rule(p)}</bdi></span> },
          { key: "change", header: "", cell: (p) => (can("people", "change") ? <Link className="font-medium hover:underline" to={`/people/${p.id}`}>{t("drive.change")}</Link> : null) },
        ]} />
        <p className="text-small text-muted">{t("drive.peopleHint")}</p>
      </div>
      <Measured at={r.at} />
    </>
  );
}
