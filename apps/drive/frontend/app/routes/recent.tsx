import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import { useEffect } from "react";
import { useLoaderData, useRouteError } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { StateMessage } from "@riwaq/ui";
import { Browser } from "../components/browser";
import { Problem } from "../components/problem";
import { Controls, useView } from "../components/toolbar";
import { api, type Item } from "../lib/api";

export async function clientLoader() {
  return (await api.get<{ items: Item[] }>("/recent")).items;
}

/** The files the person changed or added lately, newest first. */
export default function Recent() {
  const { t } = useI18n();
  const items = useLoaderData<typeof clientLoader>();
  const [view, setView] = useView();
  useEffect(() => { document.title = `${t("nav.recent")} \u00b7 ${t("brand.drive")}`; }, [t]);
  return (
    <>
      <Browser title={<h1 className="text-page">{t("nav.recent")}</h1>} controls={<Controls view={view} onView={setView} />} items={items} view={view} place sections={false}
        empty={<div className="rounded-2xl bg-surface"><StateMessage art={emptyList} title={t("empty.recent")}>{t("empty.recentHint")}</StateMessage></div>} />
    </>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
