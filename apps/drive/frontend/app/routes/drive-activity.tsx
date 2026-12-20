import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import { useState } from "react";
import { useLoaderData, useRouteError, useRouteLoaderData, type ClientLoaderFunctionArgs } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, StateMessage } from "@riwaq/ui";
import { Problem } from "../components/problem";
import { useFail } from "../components/share";
import { api, type Drive, type Event } from "../lib/api";

export async function clientLoader({ params }: ClientLoaderFunctionArgs) {
  return (await api.get<{ items: Event[] }>(`/drives/${params.id}/activity`)).items;
}

/** What happened in a Shared Drive, newest first. */
export default function DriveActivity() {
  const { t, format } = useI18n();
  const fail = useFail();
  const d = useRouteLoaderData("routes/drive") as Drive;
  const first = useLoaderData<typeof clientLoader>();
  const [events, setEvents] = useState(first);
  const [end, setEnd] = useState(first.length < 50);
  const more = async () => {
    try {
      const next = (await api.get<{ items: Event[] }>(`/drives/${d.id}/activity`, { before: events.at(-1)!.id })).items;
      setEvents([...events, ...next]);
      setEnd(next.length < 50);
    } catch (err) { fail(err); }
  };
  if (!events.length) return <div className="rounded-2xl bg-surface"><StateMessage art={emptyList} title={t("details.noActivity")} /></div>;
  return (
    <div className="rounded-2xl bg-surface p-20">
      <ol className="flex flex-col gap-16">
        {events.map((e) => (
          <li key={e.id} className="flex gap-12">
            <Avatar name={e.actor.name || "?"} size={36} />
            <div className="min-w-0 text-small">
              <p><bdi className="font-medium">{e.actor.name || t("activity.system")}</bdi> {t(`activity.${e.action}`)} <bdi className="font-medium">{e.name}</bdi></p>
              <p className="text-caption text-muted">{format.dateTime(e.at)}</p>
            </div>
          </li>
        ))}
      </ol>
      {!end && <div className="mt-16 flex justify-center"><Button kind="secondary" onClick={() => void more()}>{t("browser.more")}</Button></div>}
    </div>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
