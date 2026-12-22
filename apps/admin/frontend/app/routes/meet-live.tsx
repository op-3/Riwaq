import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { ButtonLink, Checkbox, FilterSelect, StateMessage } from "@riwaq/ui";
import { MeetProblem, MeetTop, serverName } from "../components/meet-parts";
import { useRefresh } from "../components/monitoring-parts";
import { Search } from "../components/people-parts";
import { api } from "../lib/api";
import { useCan } from "../lib/me";
import { fromMeet, meetingQuality, type Running, type Server } from "../lib/meet";
import { LiveTable } from "./meet";
import type { Route } from "./+types/meet-live";

export function clientLoader({ request: { signal } }: Route.ClientLoaderArgs) {
  return fromMeet(async () => {
    const [live, servers] = await Promise.all([api.get<{ items: Running[] }>("/meet/live", undefined, signal), api.get<{ items: Server[] }>("/meet/servers", undefined, signal)]);
    return { live: live.items, servers: servers.items };
  });
}

export default function MeetLive({ loaderData: { data, problem } }: Route.ComponentProps) {
  const { t } = useI18n();
  const can = useCan();
  useRefresh(10_000);
  const [search, setSearch] = useState(""), [mode, setMode] = useState(""), [bad, setBad] = useState(false);
  const wanted = search.trim().toLocaleLowerCase();
  const rows = (data?.live ?? []).filter((m) => (!mode || m.mode === mode) && (!bad || meetingQuality(m) === "poor") && (!wanted || `${m.title} ${m.organizer}`.toLocaleLowerCase().includes(wanted)));
  const watch = can("meet_watch", "create") || can("roles", "change");
  return (
    <>
      <title>{`${t("meet.tabs.live")} · Riwaq Admin`}</title>
      <MeetTop title={t("meet.tabs.live")} actions={watch && data && <ButtonLink kind="secondary" icon="eye" to="/meet/supervision">{t("meet.sup.title")}</ButtonLink>} />
      {!data ? <MeetProblem problem={problem} /> : (
        <>
          <div className="mb-16 flex flex-wrap items-center gap-8">
            <Search label={t("meet.searchLive")} value={search} onChange={setSearch} />
            <FilterSelect label={t("meet.connection")} value={mode} onChange={setMode} options={[{ value: "", label: t("meet.allConnections") }, ...["sfu", "direct", "host"].map((m) => ({ value: m, label: t(`meet.modes.${m}`) }))]} />
            <Checkbox label={t("meet.problemsOnly")} checked={bad} onChange={setBad} />
            <span className="ms-auto text-caption text-muted">{t("meet.every10")}</span>
          </div>
          <LiveTable rows={rows} servers={(id) => serverName(data.servers, id, t("meet.builtinServer"))} empty={<StateMessage art={noResults} title={data.live.length ? t("meet.noMatch") : t("meet.noLive")} />} />
          <p className="mt-14 text-caption text-muted">{t("meet.neverSee")}</p>
        </>
      )}
    </>
  );
}
