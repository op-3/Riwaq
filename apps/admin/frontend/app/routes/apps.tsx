import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { ButtonLink, Card, IconTile, StateMessage, Table, TwoLine } from "@riwaq/ui";
import { APP_ICON, AppsTop, StateBadge, useAppNames } from "../components/apps-parts";
import { api, type InstalledApp } from "../lib/api";
import type { Route } from "./+types/apps";

export const clientLoader = async ({ request }: Route.ClientLoaderArgs) => (await api.get<Page<InstalledApp>>("/apps", undefined, request.signal)).items;

export default function Apps({ loaderData: apps }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useAppNames();
  const core = apps.filter((a) => a.core), installed = apps.filter((a) => !a.core);
  const fact = (label: string, value: React.ReactNode) => <div><dt className="text-small text-muted">{label}</dt><dd className="mt-2 text-body font-medium">{value}</dd></div>;
  return (
    <>
      <title>{`${t("iapp.title")} · Riwaq Admin`}</title>
      <AppsTop />
      <div className="flex flex-col gap-16">
        {installed.length === 0 && <Card><StateMessage art={emptyList} title={t("iapp.none")}>{t("iapp.noneHint")}</StateMessage></Card>}
        {installed.map((a) => (
          <Card key={a.id}>
            <div className="flex flex-wrap items-center gap-20">
              <IconTile icon={APP_ICON[a.id] ?? "app-window"} size={64} tone="strong" />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-10"><h2 className="text-section"><bdi>{names.app(a.id)}</bdi></h2><StateBadge state={a.state} /></div>
                {names.about(a.id) && <p className="mt-4 text-body text-muted">{names.about(a.id)}</p>}
                <dl className="mt-12 flex flex-wrap gap-x-32 gap-y-10">
                  {fact(t("iapp.version"), a.version ? <bdi dir="ltr">{a.version}</bdi> : t("iapp.notReported"))}
                  {fact(t("iapp.peopleWithAccess"), format.number(a.people ?? 0))}
                  {fact(t("iapp.installed"), format.date(a.installedAt))}
                </dl>
              </div>
              <div className="flex flex-col gap-8 max-md:w-full">
                <ButtonLink to={`/apps/${a.id}`}>{t("iapp.manage")}<span className="sr-only">{names.app(a.id)}</span></ButtonLink>
                {(a.address || a.url) && a.state === "on" && <ButtonLink kind="secondary" icon="external-link" to={a.address || a.url} external>{t("iapp.open", { name: names.app(a.id) })}</ButtonLink>}
              </div>
            </div>
          </Card>
        ))}
        <section>
          <h2 className="mb-12 text-section">{t("iapp.core")}</h2>
          <Table label={t("iapp.core")} rows={core} rowKey={(a) => a.id}
            columns={[
              { key: "service", header: t("iapp.service"), className: "max-md:w-full", cell: (a) => <TwoLine lead={<IconTile icon={APP_ICON[a.id] ?? "app-window"} size={34} />} title={<bdi>{names.app(a.id)}</bdi>} sub={names.about(a.id)} /> },
              { key: "version", header: t("iapp.version"), secondary: true, cell: (a) => (a.version ? <bdi dir="ltr">{a.version}</bdi> : <span className="text-muted">{t("iapp.notReported")}</span>) },
              { key: "state", header: t("people.status"), cell: (a) => <StateBadge state={a.state} /> },
              { key: "open", header: <span className="sr-only">{t("iapp.details")}</span>, className: "w-100", cell: (a) => <ButtonLink kind="ghost" to={`/apps/${a.id}`}>{t("iapp.details")}<span className="sr-only">{names.app(a.id)}</span></ButtonLink> },
            ]} />
          <p className="mt-12 text-small text-muted">{t("iapp.notMeasured")}</p>
        </section>
      </div>
    </>
  );
}
