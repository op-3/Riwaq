import clockArt from "@riwaq/assets/illustrations/session-expired.svg";
import { Link, useLoaderData, type ClientLoaderFunctionArgs } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { ButtonLink, StateMessage } from "@riwaq/ui";
import { MeetingRow, unanswered, useRespond } from "../components/rows";
import { api, type Occurrence } from "../lib/api";
import { dayKey, dayMonth, longDay, startOfToday } from "../lib/time";
import { useMe } from "./layout";

const VIEWS = ["all", "invitations", "mine"] as const;
type View = (typeof VIEWS)[number];
const DAYS = 14;

export async function clientLoader({ request }: ClientLoaderFunctionArgs) {
  const v = new URL(request.url).searchParams.get("view");
  const view: View = VIEWS.includes(v as View) ? (v as View) : "all";
  const from = startOfToday();
  const to = new Date(from.getTime() + DAYS * 24 * 3600 * 1000);
  // Invitations count in the tab whichever view is shown, so they are always read.
  const [list, invites] = await Promise.all([
    api.get<{ items: Occurrence[] }>("/meetings", { view, from: from.toISOString(), to: to.toISOString() }),
    view === "invitations" ? null : api.get<{ items: Occurrence[] }>("/meetings", { view: "invitations", from: from.toISOString(), to: to.toISOString() }),
  ]);
  return { view, items: list.items, invitations: (invites ?? list).items };
}

export default function Upcoming() {
  const { view, items, invitations } = useLoaderData<typeof clientLoader>();
  const { me } = useMe();
  const { t, lang } = useI18n();
  const respond = useRespond();
  const now = new Date();
  const shown = items.filter((o) => o.live || new Date(o.end) > now).filter((o) => view !== "invitations" || unanswered(o));
  const waiting = new Set(invitations.filter((o) => unanswered(o) && new Date(o.end) > now).map((o) => o.meetingId)).size;
  const days = new Map<string, Occurrence[]>();
  for (const o of shown) {
    const k = dayKey(new Date(o.start));
    days.set(k, [...(days.get(k) ?? []), o]);
  }
  const today = dayKey(now);
  const tab = "inline-flex h-34 shrink-0 items-center rounded-pill px-14 text-small text-muted hover:bg-surface aria-[current=page]:bg-ink aria-[current=page]:font-medium aria-[current=page]:text-on-dark";

  return (
    <div className="mx-auto flex max-w-[1104px] flex-col gap-16">
      <header className="flex flex-wrap items-center justify-between gap-12">
        <h1 className="text-page">{t("upcoming.title")}</h1>
        {me.may.create && <ButtonLink to="/schedule" icon="calendar-plus">{t("upcoming.schedule")}</ButtonLink>}
      </header>
      <nav aria-label={t("upcoming.views")} className="flex gap-4 overflow-x-auto">
        {VIEWS.map((v) => (
          <Link key={v} to={v === "all" ? "/upcoming" : `/upcoming?view=${v}`} aria-current={v === view ? "page" : undefined} className={tab}>
            {t(`upcoming.${v}`)}{v === "invitations" && waiting > 0 && <> · {waiting}</>}
          </Link>
        ))}
      </nav>
      {shown.length === 0 ? (
        <StateMessage art={clockArt} title={t(view === "invitations" ? "upcoming.noInvitations" : view === "mine" ? "upcoming.noMine" : "upcoming.none")}>
          {view === "all" && t("upcoming.noneHint")}
        </StateMessage>
      ) : (
        [...days].map(([k, list]) => (
          <section key={k} aria-labelledby={`d-${k}`} className="flex flex-col gap-8">
            <h2 id={`d-${k}`} className="mt-4 text-small font-medium text-muted">
              {k === today ? t("upcoming.today", { day: dayMonth(lang, now) }) : longDay(lang, new Date(list[0]!.start))}
            </h2>
            {list.map((o) => <MeetingRow key={o.meetingId + o.original} o={o} invitation={respond} />)}
          </section>
        ))
      )}
    </div>
  );
}
