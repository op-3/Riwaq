import denied from "@riwaq/assets/illustrations/access-denied.svg";
import maintenance from "@riwaq/assets/illustrations/maintenance.svg";
import alert from "@riwaq/assets/illustrations/service-alert.svg";
import { useEffect } from "react";
import { useLoaderData, useRevalidator, type ClientLoaderFunctionArgs } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Button, ButtonLink, Progress } from "@riwaq/ui";
import { AppIcon, appName } from "../components/app-icon";
import { Panel } from "../components/panel";
import { api, type Opening } from "../lib/api";

/** Asks Portal's server whether the person may open the app now. Products send people here when they refuse them. */
export async function clientLoader({ params }: ClientLoaderFunctionArgs) {
  try {
    return await api.get<Opening>(`/apps/${encodeURIComponent(params.app!)}`);
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return { id: params.app!, url: "", state: "on", allowed: false, reason: "unknown_app" } satisfies Opening;
    throw e;
  }
}

function OpeningCard({ app }: { app: Opening }) {
  const { t } = useI18n();
  const name = appName(t, app.id);
  return (
    <div className="mx-auto mt-56 flex w-200 flex-col items-center rounded-2xl bg-surface px-24 pt-32 pb-28 md:mt-120" role="status">
      <AppIcon id={app.id} size={72} />
      <p className="mt-16 text-body font-medium">{t("opening.title", { app: name })}</p>
      <Progress value={45} tone="lav" label={t("opening.progress", { app: name })} className="mt-14 w-100 animate-pulse" />
    </div>
  );
}

export default function Open() {
  const { t, format } = useI18n();
  const app = useLoaderData<typeof clientLoader>();
  const { revalidate, state } = useRevalidator();
  const name = appName(t, app.id);
  useEffect(() => {
    if (app.allowed && app.url) location.replace(app.url);
  }, [app]);
  if (app.allowed) return <OpeningCard app={app} />;
  const again = <Button kind="secondary" icon="refresh-cw" loading={state === "loading"} onClick={() => void revalidate()}>{t("maintenance.check")}</Button>;
  const back = <ButtonLink kind="secondary" to="/">{t("denied.back")}</ButtonLink>;
  if (app.reason === "maintenance")
    return <Panel art={maintenance} title={t("maintenance.title", { app: name })} actions={<>{back}{again}</>}>{t("maintenance.hint")}</Panel>;
  if (app.reason === "unavailable")
    return <Panel art={alert} title={t("unavailable.title", { app: name })} actions={<>{back}{again}</>}>{t(app.id === "drive" ? "unavailable.hint" : "unavailable.again")}</Panel>;
  const why = app.reason === "unknown_app" ? t("denied.unknown")
    : app.reason === "app_off" ? t("denied.off", { app: name })
    : app.endedAt ? t("denied.ended", { date: format.date(app.endedAt) })
    : t("denied.noAccess", { app: name });
  return <Panel art={denied} title={t("denied.title", { app: name })} actions={back}>{why}</Panel>;
}
