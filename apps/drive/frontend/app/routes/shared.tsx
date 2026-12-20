import privateFiles from "@riwaq/assets/illustrations/private-files.svg";
import { useEffect } from "react";
import { useLoaderData, useRevalidator, useRouteError } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { StateMessage } from "@riwaq/ui";
import { Browser } from "../components/browser";
import { Problem } from "../components/problem";
import { SharedSwitch } from "../components/shell";
import { Requests } from "../components/share";
import { Controls, useView } from "../components/toolbar";
import { api, type AccessRequest, type Shared } from "../lib/api";

export async function clientLoader() {
  const [shared, requests] = await Promise.all([api.get<{ items: Shared[] }>("/shared"), api.get<{ items: AccessRequest[] }>("/requests")]);
  return { items: shared.items, requests: requests.items };
}

/** What others gave the person or their groups, newest first, and the requests for access waiting for them. */
export default function SharedWithMe() {
  const { t } = useI18n();
  const { items, requests } = useLoaderData<typeof clientLoader>();
  const { revalidate } = useRevalidator();
  const [view, setView] = useView();
  useEffect(() => { document.title = `${t("nav.shared")} \u00b7 ${t("brand.drive")}`; }, [t]);
  return (
    <>
      <SharedSwitch />
      {requests.length > 0 && <div className="mb-24"><Requests list={requests} onDone={revalidate} /></div>}
      <Browser title={<h1 className="text-page">{t("nav.shared")}</h1>} controls={<Controls view={view} onView={setView} />} items={items} view={view} sections={false}
        empty={<div className="rounded-2xl bg-surface"><StateMessage art={privateFiles} title={t("empty.shared")}>{t("empty.sharedHint")}</StateMessage></div>} />
    </>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
