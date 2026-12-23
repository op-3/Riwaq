import arcade from "@riwaq/assets/brand/artwork/arcade-wide.svg";
import apps from "@riwaq/assets/illustrations/apps.svg";
import { useEffect } from "react";
import { Link, useLoaderData, useRevalidator } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, cx } from "@riwaq/ui";
import { AppIcon, appName } from "../components/app-icon";
import { Panel } from "../components/panel";
import { api, type LauncherApp } from "../lib/api";
import { partOfDay } from "../lib/greeting";
import { useMe } from "./layout";

export async function clientLoader() {
  return (await api.get<{ apps: LauncherApp[] }>("/apps")).apps;
}

function Greeting() {
  const { t, lang } = useI18n();
  const me = useMe();
  const org = lang === "ar" ? me.organization.nameAr : me.organization.nameEn;
  return (
    <div className="mt-40 text-start md:mt-72 md:text-center">
      <h1 className="text-display md:text-[52px] md:leading-[60px]"><bdi>{t(`greeting.${partOfDay(new Date().getHours())}`, { name: me.firstName || me.name })}</bdi></h1>
      {org && <p className="mt-6 text-body text-muted"><bdi>{org}</bdi></p>}
    </div>
  );
}

function Arcade() {
  return <img src={arcade} alt="" aria-hidden className="pointer-events-none mx-auto mt-auto w-full max-w-720 select-none pt-40 max-md:-mx-16 max-md:w-[calc(100%+32px)] max-md:max-w-none" />;
}

function Tile({ app }: { app: LauncherApp }) {
  const { t } = useI18n();
  const name = appName(t, app.id);
  const down = app.state !== "on";
  const sub = app.state === "unavailable" ? t("launcher.notResponding") : app.state === "maintenance" ? t("launcher.maintenance") : t(`about.${app.id}`);
  return (
    <li className="w-[calc(50%-8px)] md:w-200">
      <Link to={`/open/${app.id}`} className={cx("flex h-full flex-col items-center rounded-2xl px-16 pt-28 pb-24 text-center transition-colors md:pt-32",
        down ? "bg-surface/60" : "bg-surface hover:bg-lav-soft focus-visible:bg-lav-soft")}>
        <AppIcon id={app.id} size={72} dim={down} />
        <span className={cx("mt-16 text-section", down && "text-muted")}><bdi>{name}</bdi></span>
        {sub !== `about.${app.id}` && <span className={cx("mt-4 text-small", down ? "text-faint" : "text-muted")}>{sub}</span>}
      </Link>
    </li>
  );
}

export default function Home() {
  const { t } = useI18n();
  const list = useLoaderData<typeof clientLoader>();
  const { revalidate, state } = useRevalidator();
  const down = list.find((a) => a.state === "unavailable");
  // Apps are given, turned off and maintained while this page is open: it looks again by itself, sooner while empty.
  const every = list.length === 0 ? 5_000 : 30_000;
  useEffect(() => {
    const timer = setInterval(() => { if (!document.hidden) void revalidate(); }, every);
    return () => clearInterval(timer);
  }, [every, revalidate]);
  if (list.length === 0)
    return <Panel art={apps} title={t("empty.title")}>{t("empty.hint")}</Panel>;
  return (
    <>
      <Greeting />
      <ul aria-label={t("launcher.label")} className="mx-auto mt-32 flex w-full max-w-880 flex-wrap justify-start gap-16 md:mt-40 md:justify-center">
        {list.map((a) => <Tile key={a.id} app={a} />)}
      </ul>
      {down && (
        <div className="mx-auto mt-24 w-full max-w-560">
          <Alert tone="bad" title={t("launcher.unavailableTitle", { app: appName(t, down.id) })}
            action={<Button kind="secondary" loading={state === "loading"} onClick={() => void revalidate()}>{t("launcher.tryAgain")}</Button>}>
            {t(down.id === "drive" ? "launcher.unavailableHint" : "unavailable.again")}
          </Alert>
        </div>
      )}
      <Arcade />
    </>
  );
}

/** The loading state: the greeting and tiles take their places before the list arrives. */
