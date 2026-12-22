import { Link, useLoaderData, type ClientLoaderFunctionArgs } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, ButtonLink, Card, Icon, IconTile, StatTile, Table } from "@riwaq/ui";
import { api, type Attended, type Past, type Recording, type SessionChatLine } from "../lib/api";
import { RecordingState } from "./recordings";
import { saveCsv } from "../lib/csv";
import { clock, longDay } from "../lib/time";
import { duration } from "./history";

export async function clientLoader({ params }: ClientLoaderFunctionArgs) {
  const [a, chat] = await Promise.all([
    api.get<{ session: Past; people: Attended[] }>(`/sessions/${params.session}`),
    api.get<{ items: SessionChatLine[] }>(`/sessions/${params.session}/chat`),
  ]);
  // This meeting's recordings that the person may see, made in this session.
  const recordings = (await api.get<{ items: Recording[] }>("/recordings", { meeting: a.session.meetingId })).items.filter((r) => r.sessionId === params.session);
  return { ...a, chat: chat.items, recordings };
}

export default function Session() {
  const { session: s, people, chat, recordings } = useLoaderData<typeof clientLoader>();
  const { t, lang } = useI18n();
  const started = new Date(s.started);
  const ended = s.ended ? new Date(s.ended) : null;
  // The organizer and co-hosts see everyone; anyone else only their own time (the server decides).
  const everyone = s.organizer || people.length > 1;
  const role = (p: Attended) => (p.role === "host" ? t("room.role_host") : p.role === "cohost" ? t("room.role_cohost") : "—");
  const average = people.length ? people.reduce((n, p) => n + p.seconds, 0) / people.length : 0;
  const download = () => saveCsv(`${t("history.attendanceFile")} ${s.started.slice(0, 10)}.csv`, [
    [t("history.person"), t("history.guest"), t("history.role"), t("history.joined"), t("history.left"), t("history.minutes")],
    ...people.map((p) => [p.name, p.guest ? t("history.yes") : "", p.role === "member" ? "" : role(p), p.joined, p.left ?? "", String(Math.round(p.seconds / 60))]),
  ]);
  return (
    <div className="mx-auto flex max-w-[1104px] flex-col gap-16">
      <Link to="/history" className="inline-flex items-center gap-6 self-start text-small font-medium"><Icon name="chevron-left" size={16} />{t("nav.history")}</Link>
      <header className="flex flex-wrap items-start justify-between gap-12">
        <div className="min-w-0">
          <h1 className="text-page"><bdi>{s.title}</bdi></h1>
          <p className="mt-6 text-small text-muted">
            <bdi>{longDay(lang, started)}</bdi>, <span dir="ltr">{clock(lang, started)}{ended && `–${clock(lang, ended)}`}</span>
            {everyone && <> · {t("history.peopleCame", { count: s.people })}</>}
            {s.organizer && <> · {t("history.youHosted")}</>}
            {s.reason && s.reason !== "empty" && <> · {t(`history.reason_${s.reason}`)}</>}
          </p>
        </div>
        {everyone && people.length > 0 && <Button kind="secondary" icon="download" onClick={download}>{t("history.download")}</Button>}
      </header>
      {recordings.length > 0 && (
        <section aria-label={t("recs.title")} className="flex flex-col gap-8">
          {recordings.map((r) => (
            <div key={r.id} className="flex flex-wrap items-center gap-12 rounded-lg bg-surface px-20 py-14">
              <IconTile icon="file-video" tone="blush" size={36} />
              <div className="min-w-0 flex-1">
                <p className="text-body font-medium">{t("recs.title")}{r.part > 1 && <> · {t("recs.part", { n: r.part })}</>}</p>
                <p className="text-small text-muted">{r.durationMs ? duration(t, r.durationMs / 1000) : "—"}{r.startedBy && <> · <bdi>{t("recs.startedBy", { name: r.startedBy })}</bdi></>}</p>
              </div>
              <RecordingState r={r} />
              {r.open && <ButtonLink kind="secondary" icon="external-link" to={r.open} external>{t("recs.openRecording")}</ButtonLink>}
            </div>
          ))}
        </section>
      )}
      {everyone && (
        <div className="grid gap-12 md:grid-cols-2 lg:grid-cols-4">
          <StatTile label={t("history.cameTotal")} value={String(s.people)} />
          <StatTile label={t("history.guests")} value={String(people.filter((p) => p.guest).length)} />
          <StatTile label={t("history.average")} value={duration(t, average)} />
          <StatTile label={t("history.peak")} value={String(s.peak)} />
        </div>
      )}
      {everyone ? (
        <Table label={t("history.attendance")} rows={people} rowKey={(p) => people.indexOf(p)}
          columns={[
            { key: "who", header: t("history.person"), cell: (p) => (
              <span className="flex items-center gap-12">
                {p.guest ? <IconTile icon="user" tone="blush" size={28} /> : <Avatar name={p.name} size={28} />}
                <span className="min-w-0"><bdi className="block truncate text-small font-medium">{p.name}</bdi>{p.guest && <span className="text-caption text-muted">{t("details.guest")}</span>}</span>
              </span>
            ) },
            { key: "role", header: t("history.role"), cell: role, secondary: true },
            { key: "joined", header: t("history.joined"), cell: (p) => <span dir="ltr">{clock(lang, new Date(p.joined))}</span> },
            { key: "left", header: t("history.left"), cell: (p) => <span dir="ltr">{p.left ? clock(lang, new Date(p.left)) : "—"}</span>, secondary: true },
            { key: "time", header: t("history.timeIn"), cell: (p) => duration(t, p.seconds) },
          ]} />
      ) : (
        <Card title={t("history.yourTime")}>
          <ul className="flex flex-col divide-y divide-line">
            {people.map((p, i) => (
              <li key={i} className="flex items-center gap-12 py-10">
                <span className="flex-1 text-small" dir="ltr">{clock(lang, new Date(p.joined))}{p.left && `–${clock(lang, new Date(p.left))}`}</span>
                <span className="text-small">{duration(t, p.seconds)}</span>
              </li>
            ))}
          </ul>
        </Card>
      )}
      {everyone && <p className="text-small text-muted">{t("history.whoSees")}</p>}
      {chat.length > 0 && (
        <Card title={t("history.chat")}>
          <ul className="flex flex-col gap-12">
            {chat.map((c, i) => (
              <li key={i}>
                <p className="text-caption text-muted"><bdi>{c.mine ? t("room.you") : c.name}</bdi>{c.guest && <> · {t("details.guest")}</>} · <span dir="ltr">{clock(lang, new Date(c.at))}</span></p>
                <p className="text-small break-words whitespace-pre-wrap"><bdi>{c.text}</bdi></p>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </div>
  );
}
