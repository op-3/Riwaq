import clockArt from "@riwaq/assets/illustrations/session-expired.svg";
import { useState, type FormEvent } from "react";
import { Link, useLoaderData, useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, Icon, IconTile, TextInput, cx } from "@riwaq/ui";
import { MeetingRow, unanswered, useRespond } from "../components/rows";
import { api, cleanCode, type Occurrence } from "../lib/api";
import { clock, dayKey, longDay, partOfDay, shortDay, startOfToday } from "../lib/time";
import { useMe } from "./layout";

const WEEK = 7 * 24 * 3600 * 1000;

export async function clientLoader() {
  const from = startOfToday();
  const { items } = await api.get<{ items: Occurrence[] }>("/meetings", { from: from.toISOString(), to: new Date(from.getTime() + WEEK).toISOString() });
  return { items };
}

export default function Home() {
  const { items } = useLoaderData<typeof clientLoader>();
  const { me, actions } = useMe();
  const { t, lang } = useI18n();
  const now = new Date();
  const today = dayKey(now);
  // A meeting that is over drops off; one that is running stays until it ends.
  const current = items.filter((o) => o.live || new Date(o.end) > now);
  const todays = current.filter((o) => dayKey(new Date(o.start)) === today);
  const later = current.filter((o) => dayKey(new Date(o.start)) !== today);
  const invitations = dedupe(items.filter((o) => unanswered(o) && new Date(o.end) > now));

  return (
    <div className="mx-auto flex max-w-[1104px] flex-col gap-20">
      <header className="flex flex-wrap items-center justify-between gap-12">
        <h1 className="text-page"><bdi>{t(`home.${partOfDay(now)}`, { name: me.firstName || me.name })}</bdi></h1>
      </header>

      <div className="grid gap-12 lg:grid-cols-[280px_1fr_250px]">
        {me.may.create ? (
          <button type="button" onClick={actions.now} className="flex flex-col items-start gap-6 rounded-lg bg-ink p-20 text-start text-on-dark hover:bg-ink-2">
            <IconTile icon="video" size={40} />
            <span className="mt-18 text-card">{t("home.startNow")}</span>
            <span className="text-small text-on-dark-muted">{t("home.startNowHint")}</span>
          </button>
        ) : (
          <p className="rounded-lg bg-surface p-20 text-small text-muted">{t("home.noCreate")}</p>
        )}
        <JoinBox />
        {me.may.create && (
          <Link to="/schedule" className="flex flex-col items-start gap-6 rounded-lg bg-surface p-20 hover:bg-subtle">
            <IconTile icon="calendar-plus" tone="blush" size={40} />
            <span className="mt-18 text-card">{t("home.schedule")}</span>
            <span className="text-small text-muted">{t("home.scheduleHint")}</span>
          </Link>
        )}
      </div>

      <div className="grid items-start gap-16 lg:grid-cols-[1fr_330px]">
        <div className="flex min-w-0 flex-col gap-12">
          {current.length === 0 ? (
            <div className="flex min-h-[480px] flex-col items-center justify-center rounded-lg bg-surface px-24 py-48 text-center">
              <img src={clockArt} alt="" width={140} height={140} />
              <h2 className="mt-20 text-section">{t("home.none")}</h2>
              <p className="mt-6 max-w-420 text-body text-muted">{t("home.noneHint")}</p>
              {me.may.create && (
                <div className="mt-20 flex flex-wrap justify-center gap-10">
                  <Button kind="secondary" icon="calendar-plus" onClick={actions.schedule}>{t("home.schedule")}</Button>
                  <Button icon="video" onClick={actions.now}>{t("new.now")}</Button>
                </div>
              )}
            </div>
          ) : (
            <>
              <SectionHead title={t("home.today")} aside={<span className="text-small text-muted">{longDay(lang, now)}</span>} />
              {todays.length ? todays.map((o) => <MeetingRow key={o.meetingId + o.original} o={o} />) : <p className="rounded-lg bg-surface p-20 text-small text-muted">{t("home.noneToday")}</p>}
              {later.length > 0 && (
                <>
                  <SectionHead title={t("home.later")} aside={<Link to="/upcoming" className="flex items-center gap-6 text-small font-medium"><Icon name="chevron-right" size={16} />{t("home.allUpcoming")}</Link>} />
                  {later.map((o) => <MeetingRow key={o.meetingId + o.original} o={o} showDay />)}
                </>
              )}
            </>
          )}
        </div>
        {invitations.length > 0 && <Invitations list={invitations} />}
      </div>
    </div>
  );
}

function dedupe(list: Occurrence[]) {
  const seen = new Set<string>();
  return list.filter((o) => !seen.has(o.meetingId) && seen.add(o.meetingId));
}

function SectionHead({ title, aside }: { title: string; aside?: React.ReactNode }) {
  return <div className="mt-8 flex items-center justify-between gap-12"><h2 className="text-card">{title}</h2>{aside}</div>;
}

function JoinBox() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [typed, setTyped] = useState("");
  const [bad, setBad] = useState(false);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const code = cleanCode(typed);
    if (!code) return setBad(true);
    void navigate(`/${code}`);
  };
  return (
    <form onSubmit={submit} className="flex flex-col gap-12 rounded-lg bg-surface p-20">
      <label htmlFor="join-code" className="text-body font-medium">{t("home.join")}</label>
      <div className="flex gap-8">
        <div className="relative min-w-0 flex-1">
          <span className="pointer-events-none absolute inset-y-0 start-14 flex items-center text-muted"><Icon name="link" size={16} /></span>
          <TextInput id="join-code" ltr value={typed} placeholder={t("home.joinPlaceholder")} autoComplete="off" spellCheck={false} aria-invalid={bad || undefined}
            aria-describedby="join-hint" className="ps-40 rtl:ps-12 rtl:pe-40" onChange={(e) => { setTyped(e.target.value); setBad(false); }} />
        </div>
        <Button type="submit" kind="secondary" disabled={!typed.trim()}>{t("home.joinButton")}</Button>
      </div>
      <p id="join-hint" role={bad ? "alert" : undefined} className={cx("text-small", bad ? "text-bad" : "text-muted")}>{bad ? t("home.joinBad") : t("home.joinHint")}</p>
    </form>
  );
}

function Invitations({ list }: { list: Occurrence[] }) {
  const { t, lang } = useI18n();
  const { busy, respond } = useRespond();
  return (
    <section aria-labelledby="invitations" className="flex flex-col gap-12">
      <div className="mt-8 flex items-center justify-between">
        <h2 id="invitations" className="text-card">{t("home.invitations")}</h2>
        <span className="inline-flex h-24 items-center gap-6 rounded-pill bg-ink px-10 text-caption text-on-dark"><span aria-hidden className="size-6 rounded-pill bg-on-dark" />{list.length}</span>
      </div>
      <ul className="flex flex-col divide-y divide-line rounded-lg bg-surface px-16">
        {list.map((o) => (
          <li key={o.meetingId} className="flex flex-col gap-12 py-16">
            <div className="flex items-start gap-12">
              <Avatar name={o.organizerName} size={36} />
              <div className="min-w-0">
                <h3 className="truncate text-small font-medium"><bdi>{o.title}</bdi></h3>
                <p className="text-caption text-muted"><bdi>{shortDay(lang, new Date(o.start))}</bdi>, <span dir="ltr">{clock(lang, new Date(o.start))}</span> · <bdi>{t("meeting.from", { name: o.organizerName })}</bdi></p>
              </div>
            </div>
            <div className="grid grid-cols-2 gap-8">
              <Button kind="secondary" loading={busy === o.meetingId + "yes"} disabled={!!busy} onClick={() => void respond(o, "yes")}>{t("meeting.accept")}</Button>
              <Button kind="ghost" loading={busy === o.meetingId + "no"} disabled={!!busy} onClick={() => void respond(o, "no")}>{t("meeting.decline")}</Button>
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}
