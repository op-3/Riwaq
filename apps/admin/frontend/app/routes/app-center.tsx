import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, ButtonLink, Card, Icon, StateMessage } from "@riwaq/ui";
import { AppsTop } from "../components/apps-parts";
import { CatalogIcon, catalogName, catalogSummary, isPart, unmet } from "../components/catalog";
import { NoAgent, Stale, steady, useRefresh } from "../components/monitoring-parts";
import { api, type CatalogView } from "../lib/api";
import type { Route } from "./+types/app-center";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return steady("app-center", () => api.get<CatalogView>("/app-center", undefined, request.signal), request.signal);
}

export default function AppCenter({ loaderData: { data: v, stale } }: Route.ComponentProps) {
  const { t, format, lang } = useI18n();
  const running = v.last && (v.last.state === "running" || v.last.state === "waiting") ? v.last : null;
  useRefresh(running ? 3000 : 60_000);
  return (
    <>
      <title>{`${t("center.title")} · Riwaq Admin`}</title>
      <AppsTop actions={v.release && <p className="text-small text-muted">{t("center.from", { version: v.release.version, date: format.date(v.release.published) })}</p>} />
      <Stale stale={stale} />
      {v.agent.state !== "connected" ? <Card><NoAgent agent={v.agent} /></Card> : (
        <div className="flex flex-col gap-24">
          {running && (
            <Alert tone="info" title={t(running.kind === "app.remove" ? "center.removing" : "center.installing", { name: catalogName(v.apps.find((a) => a.id === running.params?.app), running.params?.app ?? "", lang) })}
              action={<ButtonLink kind="secondary" to={`/monitoring/agent/operations/${running.id}`}>{t("center.follow")}</ButtonLink>} />
          )}
          {v.apps.length === 0 && <Card><StateMessage art={emptyList} title={t("center.empty")}>{t("center.emptyHint")}</StateMessage></Card>}
          <ul className="grid gap-16 md:grid-cols-2 lg:grid-cols-3">
            {/* The parts of a product are on its own page; live captions, a component by itself, is here too. */}
            {v.apps.filter((a) => !isPart(a) || a.id === "meet-captions").map((a) => {
              const name = catalogName(a, a.id, lang), needs = unmet(a, v.apps);
              return (
                <li key={a.id} aria-labelledby={`app-${a.id}`} className="flex flex-col gap-16 rounded-xl bg-surface p-24">
                  <div className="flex items-center gap-14">
                    <CatalogIcon id={a.id} size={56} />
                    <div className="min-w-0"><h2 id={`app-${a.id}`} className="text-card"><bdi>{name}</bdi></h2><p className="text-small text-muted">{t("center.by")}</p></div>
                  </div>
                  <p className="flex-1 text-body text-muted">{catalogSummary(a, lang)}</p>
                  <div className="flex flex-wrap items-center justify-between gap-12">
                    {a.installed ? <Badge tone="ok">{t("center.installedVersion", { version: a.version })}</Badge>
                      : needs.length > 0 ? <Badge tone="neutral">{t("center.needs", { name: catalogName(needs[0], "", lang) })}</Badge>
                        : <span className="text-small text-muted">{t("center.versionSize", { version: a.version, size: format.bytes(a.size) })}</span>}
                    {a.installed ? <ButtonLink kind="secondary" to={isPart(a) ? `/apps/center/${a.id}` : `/apps/${a.id}`}>{t("center.manage")}<span className="sr-only"> <bdi>{name}</bdi></span></ButtonLink>
                      : <ButtonLink kind={needs.length > 0 ? "secondary" : "primary"} icon={needs.length > 0 ? undefined : "download"} to={`/apps/center/${a.id}`}>{t(needs.length > 0 ? "iapp.details" : "center.install")}<span className="sr-only"> <bdi>{name}</bdi></span></ButtonLink>}
                  </div>
                </li>
              );
            })}
          </ul>
          <Card className="border-2 border-dashed border-line bg-transparent">
            <div className="flex flex-col items-start gap-8">
              <Icon name="package" size={28} />
              <h2 className="text-card">{t("center.offlineTitle")}</h2>
              <p className="text-body text-muted">{t("center.offlineHint")}</p>
              <Link to="/updates/offline" className="mt-4 inline-flex items-center gap-4 font-medium text-violet underline-offset-4 hover:underline">
                {t("center.offlineLink")}<Icon name="chevron-right" size={16} className="rtl:-scale-x-100" />
              </Link>
            </div>
          </Card>
        </div>
      )}
    </>
  );
}
