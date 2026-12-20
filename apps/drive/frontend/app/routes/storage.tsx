import { useEffect } from "react";
import { Link, useLoaderData, useRouteError } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Card, Donut } from "@riwaq/ui";
import { useActions } from "../components/actions";
import { FileIcon } from "../components/file-icon";
import { Problem } from "../components/problem";
import { api, type Storage as Usage } from "../lib/api";

export async function clientLoader() {
  return api.get<Usage>("/storage");
}

/** Where the person's space goes: current files, older versions, the trash, and uploads on their way. */
export default function Storage() {
  const { t, format } = useI18n();
  const act = useActions();
  const s = useLoaderData<typeof clientLoader>();
  useEffect(() => { document.title = `${t("nav.storage")} \u00b7 ${t("brand.drive")}`; }, [t]);
  const total = s.used + s.reserved;
  const share = s.quota ? total / s.quota : null;
  const parts = [
    { key: "current", value: s.current, tone: "ink" as const },
    { key: "versions", value: s.versions, tone: "lav" as const },
    { key: "trash", value: s.trash, tone: "pink" as const },
    { key: "reserved", value: s.reserved, tone: "dim" as const },
  ];
  const free = s.quota ? Math.max(0, s.quota - total) : 0;
  return (
    <>
      <h1 className="mb-20 text-page">{t("nav.storage")}</h1>
      {s.organizationFull && <div className="mb-16"><Alert tone="bad" title={t("storage.organizationFull")} /></div>}
      {share !== null && share >= 0.9 && !s.organizationFull && <div className="mb-16"><Alert tone="warn" title={t("storage.almostFull")}>{t("storage.almostFullHint")}</Alert></div>}
      <div className="grid gap-16 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <Card title={t("storage.yours")}>
          <div className="flex flex-wrap items-center gap-24">
            <Donut label={t("storage.yours")} slices={[...parts.map((p) => ({ label: t(`storage.${p.key}`), value: p.value, tone: p.tone })), ...(s.quota ? [{ label: t("storage.free"), value: free, tone: "rest" as const }] : [])]}>
              <span className="text-number-md">{share !== null ? format.percent(share) : format.bytes(total)}</span>
              <span className="text-caption text-muted">{share !== null ? t("storage.ofQuota", { quota: format.bytes(s.quota!) }) : t("storage.noQuota")}</span>
            </Donut>
            <dl className="flex min-w-200 flex-1 flex-col gap-10 text-small">
              {parts.map((p) => (
                <div key={p.key} className="flex items-center gap-10">
                  <span aria-hidden className={{ ink: "size-10 rounded-pill bg-ink", lav: "size-10 rounded-pill bg-lav-deep", pink: "size-10 rounded-pill bg-pink", dim: "size-10 rounded-pill bg-ink-3" }[p.tone]} />
                  <dt className="flex-1">{t(`storage.${p.key}`)}</dt><dd>{format.bytes(p.value)}</dd>
                </div>
              ))}
              {s.quota !== null && <div className="flex items-center gap-10"><span aria-hidden className="size-10 rounded-pill bg-line" /><dt className="flex-1">{t("storage.free")}</dt><dd>{format.bytes(free)}</dd></div>}
            </dl>
          </div>
          {s.trash > 0 && <p className="mt-16 text-small text-muted">{t("storage.trashHint")} <Link to="/trash" className="text-violet hover:underline">{t("storage.openTrash")}</Link></p>}
        </Card>
        <Card title={t("storage.largest")}>
          {s.largest.length === 0 ? <p className="text-small text-muted">{t("storage.nothing")}</p> : (
            <ul className="flex flex-col">
              {s.largest.map((i) => (
                <li key={i.id}>
                  <button type="button" onClick={() => act.details(i)} className="flex h-56 w-full items-center gap-12 rounded-md px-6 text-start hover:bg-canvas">
                    <FileIcon item={i} size={36} />
                    <span className="min-w-0 flex-1"><bdi className="block truncate text-small font-medium">{i.name}</bdi><span className="block truncate text-caption text-muted"><bdi>{i.parentName ?? t("nav.myDrive")}</bdi></span></span>
                    <span className="text-small">{format.bytes(i.size)}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Card>
      </div>
    </>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
