import { useState } from "react";
import { Link, useLoaderData, useNavigate, useSearchParams, type ClientLoaderFunctionArgs } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Badge, Button, ButtonLink, Card, Checkbox, ChoiceCard, Dialog, Icon, IconTile, useToast } from "@riwaq/ui";
import { failure } from "../components/problem";
import { api, type Meeting, type Person } from "../lib/api";
import { clock, longDay } from "../lib/time";

export async function clientLoader({ params }: ClientLoaderFunctionArgs) {
  return { meeting: await api.get<Meeting>(`/meetings/${params.id}`) };
}

/** "Every Monday until 29 March", "Every 2 weeks, 10 times", "Every day". */
export function repeatText(t: (k: string, p?: Record<string, string | number>) => string, lang: "en" | "ar", m: Meeting): string {
  const r = m.repeat;
  if (!r) return "";
  const n = r.interval && r.interval > 1 ? r.interval : 1;
  let every = t(`repeat.${r.freq}`, { count: n });
  if (r.freq === "weekly" && n === 1 && r.days?.length) {
    const names = r.days.map((d) => new Intl.DateTimeFormat(lang === "ar" ? "ar-u-nu-latn" : "en-GB", { weekday: "long" }).format(new Date(Date.UTC(2024, 0, 7 + d))));
    every = t("repeat.onDays", { days: names.join(lang === "ar" ? " و" : ", ") });
  }
  if (r.until) return t("repeat.until", { every, date: new Intl.DateTimeFormat(lang === "ar" ? "ar-u-nu-latn" : "en-GB", { day: "numeric", month: "long", timeZone: "UTC" }).format(new Date(`${r.until}T00:00:00Z`)) });
  if (r.count) return t("repeat.times", { every, count: r.count });
  return every;
}

export default function MeetingPage() {
  const { meeting: m } = useLoaderData<typeof clientLoader>();
  const { t, lang } = useI18n();
  const [params] = useSearchParams();
  const occurrence = params.get("occurrence");
  const [cancelling, setCancelling] = useState(false);
  const toast = useToast();
  const link = m.link;
  const start = m.startsAt ? new Date(occurrence ?? m.startsAt) : null;
  const end = start ? new Date(start.getTime() + m.minutes * 60000) : null;
  const copy = async () => {
    try { await navigator.clipboard.writeText(link); toast({ tone: "ok", text: t("meeting.copied") }); } catch { /* the link is on the page to copy by hand */ }
  };
  const answered = m.people.filter((p) => p.response && p.response !== "none").length;

  return (
    <div className="mx-auto flex max-w-[1104px] flex-col gap-16">
      <Link to="/upcoming" className="inline-flex items-center gap-6 self-start text-small font-medium"><Icon name="chevron-left" size={16} />{t("nav.upcoming")}</Link>
      <header className="flex flex-wrap items-start justify-between gap-16">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-12">
            <h1 className="text-page"><bdi>{m.title}</bdi></h1>
            {m.repeat && <Badge tone="info">{t(`repeat.badge_${m.repeat.freq}`)}</Badge>}
            {m.cancelled && <Badge tone="bad">{t("details.cancelled")}</Badge>}
            {m.live && <Badge tone="ok">{t("details.running", { count: m.live.people })}</Badge>}
          </div>
          {start && end && (
            <p className="mt-6 text-small text-muted">
              <bdi>{longDay(lang, start)}</bdi>, <span dir="ltr">{clock(lang, start)}–{clock(lang, end)}</span> · <bdi>{m.timeZone}</bdi>
              {m.repeat && <> · <bdi>{repeatText(t, lang, m)}</bdi></>}
            </p>
          )}
        </div>
        {!m.cancelled && (
          <div className="flex flex-wrap gap-8">
            {m.canEdit && <Button kind="ghost" icon="calendar-x" onClick={() => setCancelling(true)}>{t("details.cancel")}</Button>}
            {m.canEdit && <ButtonLink kind="secondary" icon="pencil" to={`/meetings/${m.id}/edit${occurrence ? `?occurrence=${encodeURIComponent(occurrence)}` : ""}`}>{t("details.edit")}</ButtonLink>}
            <ButtonLink icon="video" to={`/${m.code}`}>{t("meeting.join")}</ButtonLink>
          </div>
        )}
      </header>

      <div className="grid items-start gap-16 lg:grid-cols-[1fr_340px]">
        <div className="flex min-w-0 flex-col gap-16">
          <Card title={t("details.linkAndCode")}>
            <div className="flex flex-wrap gap-8">
              <span className="flex h-42 min-w-0 flex-1 items-center gap-10 rounded-pill px-16 ring-1 ring-inset ring-line-2"><Icon name="link" size={16} /><span className="truncate text-small" dir="ltr">{link.replace(/^https?:\/\//, "")}</span></span>
              <Button kind="secondary" icon="copy" onClick={() => void copy()}>{t("meeting.copy")}</Button>
            </div>
            <dl className="mt-16 grid grid-cols-[180px_1fr] gap-y-12 text-small">
              <dt className="text-muted">{t("details.code")}</dt><dd className="font-medium" dir="ltr">{m.code.replaceAll("-", " ")}</dd>
              <dt className="text-muted">{t("details.access")}</dt><dd>{t(`details.access_${m.access}`)}</dd>
            </dl>
          </Card>
          {m.description && <Card title={t("details.agenda")}><p className="text-body whitespace-pre-line"><bdi>{m.description}</bdi></p></Card>}
          <Card title={t("details.settings")}>
            <dl className="grid grid-cols-[180px_1fr] gap-y-12 text-small">
              <dt className="text-muted">{t("details.waitingRoom")}</dt><dd>{t(`details.waiting_${m.waitingRoom}`)}</dd>
              <dt className="text-muted">{t("details.sharing")}</dt><dd>{t(`details.share_${m.settings.share}`)}</dd>
              <dt className="text-muted">{t("details.chat")}</dt><dd>{t(`details.chat_${m.settings.chat}`)}</dd>
              <dt className="text-muted">{t("details.security")}</dt><dd>{t(m.e2ee ? "details.e2ee" : "details.transit")}</dd>
            </dl>
          </Card>
        </div>
        <Card title={t("details.people", { count: m.people.length + 1 })}>
          <ul className="flex flex-col divide-y divide-line">
            <li className="flex items-center gap-12 py-10">
              <Avatar name={m.organizerName} size={36} />
              <div className="min-w-0 flex-1"><p className="truncate text-small font-medium"><bdi>{m.organizerName}</bdi></p><p className="text-caption text-muted">{t("details.organizer")}</p></div>
            </li>
            {m.people.map((p) => <PersonRow key={p.id} p={p} />)}
          </ul>
          {m.you === "organizer" && m.people.length > 0 && <p className="mt-12 text-caption text-muted">{t("details.answered", { n: answered, count: m.people.length })}</p>}
        </Card>
      </div>
      {cancelling && <CancelDialog m={m} occurrence={occurrence} onClose={() => setCancelling(false)} />}
    </div>
  );
}

function PersonRow({ p }: { p: Person }) {
  const { t } = useI18n();
  const icon = p.response === "yes" ? "circle-check" : p.response === "no" ? "circle-x" : "clock";
  const tone = p.response === "yes" ? "text-ok" : p.response === "no" ? "text-bad" : "text-muted";
  const role = [p.guest ? t("details.guest") : null, p.role === "cohost" ? t("room.role_cohost") : null, t(`details.response_${p.response || "none"}`)].filter(Boolean).join(" · ");
  return (
    <li className="flex items-center gap-12 py-10">
      {p.guest ? <IconTile icon="mail" tone="blush" size={36} /> : <Avatar name={p.name} size={36} />}
      <div className="min-w-0 flex-1">
        <p className="truncate text-small font-medium"><bdi dir={p.guest ? "ltr" : undefined}>{p.name}</bdi></p>
        <p className="text-caption text-muted">{role}</p>
      </div>
      <Icon name={icon} size={18} className={tone} label={t(`details.response_${p.response || "none"}`)} />
    </li>
  );
}

function CancelDialog({ m, occurrence, onClose }: { m: Meeting; occurrence: string | null; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const navigate = useNavigate();
  const [which, setWhich] = useState<"one" | "all">(occurrence ? "one" : "all");
  const [notify, setNotify] = useState(true);
  const [busy, setBusy] = useState(false);
  const go = async () => {
    setBusy(true);
    try {
      const q = new URLSearchParams({ notify: String(notify) });
      if (which === "one" && occurrence) q.set("occurrence", occurrence);
      await api.delete(`/meetings/${m.id}?${q}`);
      toast({ tone: "ok", text: t(which === "one" ? "details.cancelledOne" : "details.cancelledAll") });
      void navigate("/upcoming");
    } catch (err) {
      setBusy(false);
      toast({ tone: "bad", text: failure(t, err) });
    }
  };
  return (
    <Dialog width={480} tone="bad" icon="calendar-x" title={t("details.cancelTitle")} description={t("details.cancelHint")} onClose={onClose} onSubmit={() => void go()}
      footer={<><Button kind="secondary" onClick={onClose}>{t("details.keep")}</Button><Button type="submit" kind="danger" loading={busy}>{t("details.cancel")}</Button></>}>
      {m.repeat && occurrence && (
        <div className="flex flex-col gap-8">
          <ChoiceCard name="which" checked={which === "one"} onChange={() => setWhich("one")} title={t("details.thisOne")} />
          <ChoiceCard name="which" checked={which === "all"} onChange={() => setWhich("all")} title={t("details.allOfThem")} />
        </div>
      )}
      {m.people.length > 0 && <Checkbox checked={notify} onChange={setNotify} label={t("details.tellPeople")} />}
    </Dialog>
  );
}
