import shared from "@riwaq/assets/brand/folders/folder-shared.svg";
import { useEffect } from "react";
import { Outlet, useLoaderData, useRouteError, type ClientLoaderFunctionArgs } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Tabs } from "@riwaq/ui";
import { Problem } from "../components/problem";
import { api, type Drive } from "../lib/api";

export async function clientLoader({ params }: ClientLoaderFunctionArgs) {
  return api.get<Drive>(`/drives/${params.id}`);
}

export const manages = (d: Drive) => d.role === "manager";

/** A Shared Drive: its name and size, and its files, members, activity, trash and settings. */
export default function DriveLayout() {
  const { t, format } = useI18n();
  const d = useLoaderData<typeof clientLoader>();
  useEffect(() => { document.title = `${d.name} \u00b7 ${t("brand.drive")}`; }, [d.name, t]);
  const base = `/drives/${d.id}`;
  const used = d.quotaBytes ? t("storage.usedOf", { used: format.bytes(d.usedBytes), quota: format.bytes(d.quotaBytes) }) : t("storage.used", { used: format.bytes(d.usedBytes) });
  return (
    <>
      <header className="mb-16 flex items-center gap-16">
        <img src={shared} alt="" width={64} height={52} />
        <div className="min-w-0">
          <h1 dir="auto" className="truncate text-page">{d.name}</h1>
          <p className="text-small text-muted">{[d.description, t("share.members", { count: d.members, n: format.number(d.members) }), used].filter(Boolean).join(" \u00b7 ")}</p>
        </div>
      </header>
      <Tabs label={d.name} items={[
        { to: base, label: t("drives.files"), end: true },
        { to: `${base}/members`, label: t("drives.members") },
        { to: `${base}/activity`, label: t("drives.activity") },
        ...(manages(d) ? [{ to: `${base}/trash`, label: t("nav.trash") }, { to: `${base}/settings`, label: t("drives.settingsTab") }] : []),
      ]} />
      <div className="mt-20"><Outlet /></div>
    </>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
