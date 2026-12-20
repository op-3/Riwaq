import addFiles from "@riwaq/assets/illustrations/add-files.svg";
import { useEffect } from "react";
import { Link, useLoaderData, useNavigate, useRouteError } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Card, MoreLink, SearchInput, StateMessage } from "@riwaq/ui";
import { useActions } from "../components/actions";
import { LockMark } from "../components/browser";
import { FileIcon } from "../components/file-icon";
import { Problem } from "../components/problem";
import { api, type Event, type Item } from "../lib/api";
import { useMe } from "../lib/place";

export async function clientLoader() {
  const [recent, starred, activity] = await Promise.all([
    api.get<{ items: Item[] }>("/recent"),
    api.get<{ items: Item[] }>("/favorites"),
    api.get<{ items: Event[] }>("/activity"),
  ]);
  return { recent: recent.items.slice(0, 8), folders: starred.items.filter((i) => i.kind === "folder").slice(0, 6), activity: activity.items.slice(0, 8) };
}

/** Where Drive opens: the person's recent files, the folders they starred, and what changed in their drive. */
export default function Home() {
  const { t, format } = useI18n();
  const me = useMe();
  const act = useActions();
  const navigate = useNavigate();
  const { recent, folders, activity } = useLoaderData<typeof clientLoader>();
  useEffect(() => { document.title = t("brand.drive"); }, [t]);
  const nothing = !recent.length && !folders.length && !activity.length;
  return (
    <>
      <div className="mb-24 flex flex-wrap items-center justify-between gap-16">
        <h1 className="text-page"><bdi>{t("home.hello", { name: me.firstName || me.name })}</bdi></h1>
        <form role="search" className="w-full max-w-420 max-md:hidden" onSubmit={(e) => { e.preventDefault(); const q = String(new FormData(e.currentTarget).get("q")).trim(); if (q) navigate(`/search?q=${encodeURIComponent(q)}`); }}>
          <SearchInput name="q" label={t("search.placeholder")} />
        </form>
      </div>
      {nothing ? (
        <div className="rounded-2xl bg-surface"><StateMessage art={addFiles} title={t("home.emptyTitle")}>{t("home.emptyHint")}</StateMessage></div>
      ) : (
        <div className="grid gap-16 lg:grid-cols-[minmax(0,1fr)_320px]">
          <div className="flex min-w-0 flex-col gap-16">
            {folders.length > 0 && (
              <section aria-labelledby="quick">
                <div className="mb-12 flex items-center justify-between"><h2 id="quick" className="text-card">{t("home.quick")}</h2><MoreLink to="/starred">{t("home.allStarred")}</MoreLink></div>
                <ul className="grid grid-cols-[repeat(auto-fill,minmax(200px,1fr))] gap-12">
                  {folders.map((f) => (
                    <li key={f.id}>
                      <Link to={`/folders/${f.id}`} className="flex h-72 items-center gap-12 rounded-lg bg-surface px-16 hover:bg-lav-soft">
                        <FileIcon item={f} size={36} /><span dir="auto" className="min-w-0 truncate text-body font-medium">{f.name}</span>
                      </Link>
                    </li>
                  ))}
                </ul>
              </section>
            )}
            <Card title={t("home.recent")} action={<MoreLink to="/recent">{t("home.allRecent")}</MoreLink>}>
              {recent.length === 0 ? <p className="text-small text-muted">{t("empty.recentHint")}</p> : (
                <table className="w-full text-small">
                  <thead><tr className="h-36 text-start text-caption text-muted">
                    <th scope="col" className="text-start font-normal">{t("browser.name")}</th>
                    <th scope="col" className="text-start font-normal max-md:hidden">{t("browser.place")}</th>
                    <th scope="col" className="text-start font-normal max-md:hidden">{t("browser.changed")}</th>
                    <th scope="col" className="text-end font-normal max-md:hidden">{t("browser.size")}</th>
                  </tr></thead>
                  <tbody>
                    {recent.map((i) => (
                      <tr key={i.id} className="h-56 border-t border-line">
                        <td className="pe-10">
                          <button type="button" onClick={() => act.details(i)} className="flex min-w-0 items-center gap-12 text-start">
                            <FileIcon item={i} size={36} /><bdi className="truncate font-medium">{i.name}</bdi><LockMark it={i} />
                          </button>
                        </td>
                        <td className="pe-10 max-md:hidden">
                          <Link to={i.parentId ? `/folders/${i.parentId}` : "/my-drive"} className="hover:underline"><bdi>{i.parentName ?? t("nav.myDrive")}</bdi></Link>
                        </td>
                        <td className="pe-10 max-md:hidden">{format.when(i.modifiedAt)}</td>
                        <td className="text-end max-md:hidden">{format.bytes(i.size)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </Card>
          </div>
          <Card title={t("home.whatsNew")}>
            {activity.length === 0 ? <p className="text-small text-muted">{t("details.noActivity")}</p> : (
              <ol className="flex flex-col gap-14">
                {activity.map((e) => (
                  <li key={e.id} className="flex gap-10">
                    <Avatar name={e.actor.name || "?"} size={32} />
                    <div className="min-w-0 text-small">
                      <p><bdi className="font-medium">{e.actor.name || t("activity.system")}</bdi> {t(`activity.${e.action}`)} <bdi className="font-medium">{e.name}</bdi></p>
                      <p className="text-caption text-muted">{format.ago(e.at)}</p>
                    </div>
                  </li>
                ))}
              </ol>
            )}
          </Card>
        </div>
      )}
    </>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
