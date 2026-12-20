import teamFiles from "@riwaq/assets/illustrations/team-files.svg";
import { useEffect } from "react";
import { useLoaderData, useRouteError, useRouteLoaderData, type ClientLoaderFunctionArgs } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Button, StateMessage } from "@riwaq/ui";
import { useActions } from "../components/actions";
import { Browser } from "../components/browser";
import { Problem } from "../components/problem";
import { Controls, sortParams, usePaged, useView } from "../components/toolbar";
import { api, type Drive, type Page } from "../lib/api";
import { useSetPlace } from "../lib/place";

export async function clientLoader({ params, request }: ClientLoaderFunctionArgs) {
  const { sort, order } = sortParams(new URL(request.url));
  return { page: await api.get<Page>("/items", { space: params.id, sort, order, size: 100 }), sort, order };
}

/** The top of a Shared Drive. New folders and uploads go here; viewers only look. */
export default function DriveFiles() {
  const { t } = useI18n();
  const act = useActions();
  const d = useRouteLoaderData("routes/drive") as Drive;
  const { page, sort, order } = useLoaderData<typeof clientLoader>();
  const [view, setView] = useView();
  const setPlace = useSetPlace();
  const list = usePaged(page, "/items", { space: d.id, sort, order, size: 100 });
  const writable = d.role !== "viewer";
  useEffect(() => {
    setPlace({ id: null, name: d.name, writable, space: d.id });
    return () => setPlace({ id: null, name: null, writable: true });
  }, [d.id, d.name, writable, setPlace]);
  return (
    <Browser key={d.id} title={<h2 className="sr-only">{t("drives.files")}</h2>} controls={<Controls view={view} onView={setView} sort />}
      items={list.items} view={view} more={list.more} onMore={list.loadMore}
      empty={(
        <div className="rounded-2xl bg-surface">
          <StateMessage art={teamFiles} title={t("drives.empty")}
            actions={writable && <Button icon="folder-plus" kind="secondary" onClick={() => act.newFolder(null, d.id)}>{t("actions.newFolder")}</Button>}>
            {writable ? t("empty.dropHint") : t("empty.readOnly")}
          </StateMessage>
        </div>
      )} />
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
