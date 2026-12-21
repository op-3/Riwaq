import { Link, useLoaderData, type ClientLoaderFunctionArgs } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Card, Icon, IconTile, StatTile } from "@riwaq/ui";
import { api, type Attended, type Past } from "../lib/api";
import { clock, longDay } from "../lib/time";
import { duration } from "./history";

export async function clientLoader({ params }: ClientLoaderFunctionArgs) {
  return await api.get<{ session: Past; people: Attended[] }>(`/sessions/${params.session}`);
}

export default function Session() {
  const { session: s, people } = useLoaderData<typeof clientLoader>();
  const { t, lang } = useI18n();
  const started = new Date(s.started);
  const ended = s.ended ? new Date(s.ended) : null;
  // The organizer and co-hosts see everyone; anyone else only their own time (the server decides).
  const everyone = s.organizer || people.length > 1;
  return (
    <div className="mx-auto flex max-w-[1104px] flex-col gap-16">
      <Link to="/history" className="inline-flex items-center gap-6 self-start text-small font-medium"><Icon name="chevron-left" size={16} />{t("nav.history")}</Link>
      <header>
        <h1 className="text-page"><bdi>{s.title}</bdi></h1>
        <p className="mt-6 text-small text-muted">
          <bdi>{longDay(lang, started)}</bdi>, <span dir="ltr">{clock(lang, started)}{ended && `–${clock(lang, ended)}`}</span>
          {s.reason && s.reason !== "empty" && <> · {t(`history.reason_${s.reason}`)}</>}
        </p>
      </header>
      {everyone && (
        <div className="grid gap-12 sm:grid-cols-3">
          <StatTile label={t("history.length")} value={ended ? duration(t, (ended.getTime() - started.getTime()) / 1000) : t("history.running")} />
          <StatTile label={t("history.cameTotal")} value={String(s.people)} />
          <StatTile label={t("history.peak")} value={String(s.peak)} />
        </div>
      )}
      <Card title={t(everyone ? "history.attendance" : "history.yourTime")}>
        <ul className="flex flex-col divide-y divide-line">
          {people.map((p, i) => (
            <li key={`${p.userId ?? p.name}-${i}`} className="flex items-center gap-12 py-10">
              {p.guest ? <IconTile icon="user" tone="blush" size={36} /> : <Avatar name={p.name} size={36} />}
              <div className="min-w-0 flex-1">
                <p className="truncate text-small font-medium"><bdi>{p.name}</bdi></p>
                <p className="text-caption text-muted">
                  {[p.guest ? t("details.guest") : null, p.role === "host" ? t("room.role_host") : p.role === "cohost" ? t("room.role_cohost") : null].filter(Boolean).join(" · ")}
                  {(p.guest || p.role === "host" || p.role === "cohost") && " · "}
                  <span dir="ltr">{clock(lang, new Date(p.joined))}{p.left && `–${clock(lang, new Date(p.left))}`}</span>
                </p>
              </div>
              <span className="text-small">{duration(t, p.seconds)}</span>
            </li>
          ))}
        </ul>
      </Card>
    </div>
  );
}
