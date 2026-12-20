import addFiles from "@riwaq/assets/illustrations/add-files.svg";
import { useEffect } from "react";
import { Link, useLoaderData, useParams, useRouteError, type ClientLoaderFunctionArgs } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Button, Icon, IconButton, StateMessage } from "@riwaq/ui";
import { useActions } from "../components/actions";
import { Browser } from "../components/browser";
import { Problem } from "../components/problem";
import { Controls, sortParams, usePaged, useView } from "../components/toolbar";
import { api, canEdit, type Details, type Page } from "../lib/api";
import { topOf, useMe, useSetPlace } from "../lib/place";


export async function clientLoader({ params, request }: ClientLoaderFunctionArgs) {
  const { sort, order } = sortParams(new URL(request.url));
  const id = params.id ?? null;
  const [page, folder] = await Promise.all([
    api.get<Page>("/items", { folder: id, sort, order, size: 100 }),
    id ? api.get<Details>(`/items/${id}`) : Promise.resolve(null),
  ]);
  return { page, folder, sort, order };
}

export default function Folder() {
  const { t } = useI18n();
  const act = useActions();
  const { page, folder, sort, order } = useLoaderData<typeof clientLoader>();
  const [view, setView] = useView();
  const setPlace = useSetPlace();
  const me = useMe();
  const list = usePaged(page, "/items", { folder: folder?.id, sort, order, size: 100 });
  const writable = !folder || canEdit(folder);

  useEffect(() => {
    setPlace({ id: folder?.id ?? null, name: folder?.name ?? null, writable });
    return () => setPlace({ id: null, name: null, writable: true });
  }, [folder?.id, folder?.name, writable, setPlace]);
  useEffect(() => { document.title = `${folder?.name ?? t("nav.myDrive")} \u00b7 ${t("brand.drive")}`; }, [folder?.name, t]);

  const top = topOf(folder, me.id, t);
  const title = folder ? (
    <div>
      <nav aria-label={t("browser.path")} className="flex flex-wrap items-center gap-4 text-small text-muted">
        <Link to={top.to} className="hover:text-text hover:underline"><bdi>{top.label}</bdi></Link>
        {folder.path.map((p) => (
          <span key={p.id} className="flex items-center gap-4"><Icon name="chevron-right" size={14} className="flip-rtl" /><Link to={`/folders/${p.id}`} className="hover:text-text hover:underline"><bdi>{p.name}</bdi></Link></span>
        ))}
      </nav>
      <h1 dir="auto" className="truncate text-page">{folder.name}</h1>
    </div>
  ) : <h1 className="text-page">{t("nav.myDrive")}</h1>;

  return (
    <>
      <Browser key={`${folder?.id}`} title={title}
        controls={<Controls view={view} onView={setView} sort extra={folder && <IconButton icon="info" label={t("actions.details")} onClick={() => act.details(folder)} />} />}
        items={list.items} view={view} more={list.more} onMore={list.loadMore}
        empty={(
          <div className="rounded-2xl bg-surface">
            <StateMessage art={addFiles} title={folder ? t("empty.folder") : t("empty.myDrive")}
              actions={writable && <Button icon="folder-plus" kind="secondary" onClick={() => act.newFolder(folder?.id ?? null)}>{t("actions.newFolder")}</Button>}>
              {writable ? t("empty.dropHint") : t("empty.readOnly")}
            </StateMessage>
          </div>
        )} />
    </>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} requestFor={useParams().id} />;
}
