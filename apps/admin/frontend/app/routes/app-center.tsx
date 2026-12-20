import arcade from "@riwaq/assets/brand/artwork/arcade-wide.svg";
import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, ButtonLink, Card, Icon, StateMessage } from "@riwaq/ui";
import { AppsTop } from "../components/apps-parts";
import { CatalogIcon, catalogName, catalogSummary } from "../components/catalog";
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
            <Alert tone="info" title={t("center.installing", { name: catalogName(v.apps.find((a) => a.id === running.params?.app), running.params?.app ?? "", lang) })}
              action={<ButtonLink kind="secondary" to={`/monitoring/agent/operations/${running.id}`}>{t("center.follow")}</ButtonLink>} />
          )}
          {v.apps.length === 0 && <Card><StateMessage art={emptyList} title={t("center.empty")}>{t("center.emptyHint")}</StateMessage></Card>}
          {v.apps.map((a) => (
            <section key={a.id} aria-labelledby={`app-${a.id}`} className="relative flex overflow-hidden rounded-xl bg-lav">
              <div className="relative z-10 flex min-w-0 flex-1 flex-col items-start gap-16 p-24 md:p-40">
                <CatalogIcon id={a.id} size={80} />
                <div>
                  <h2 id={`app-${a.id}`} className="text-display"><bdi>{catalogName(a, a.id, lang)}</bdi></h2>
                  {catalogSummary(a, lang) && <p className="mt-8 max-w-560 text-card">{catalogSummary(a, lang)}</p>}
                </div>
                <div className="flex flex-wrap items-center gap-16">
                  {a.installed
                    ? <ButtonLink kind="secondary" icon="settings" to={`/apps/${a.id}`}>{t("center.manage")}</ButtonLink>
                    : <ButtonLink icon="download" to={`/apps/center/${a.id}`}>{t("center.install")}<span className="sr-only"> <bdi>{catalogName(a, a.id, lang)}</bdi></span></ButtonLink>}
                  <p className="text-body">
                    {a.installed ? t("center.installedVersion", { version: a.version }) : t("center.versionSize", { version: a.version, size: format.bytes(a.size) })}
                  </p>
                </div>
              </div>
              <img src={arcade} alt="" className="pointer-events-none absolute inset-y-0 end-0 h-full w-auto opacity-90 max-lg:hidden" />
            </section>
          ))}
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
