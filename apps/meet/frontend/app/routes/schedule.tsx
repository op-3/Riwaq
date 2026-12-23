import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { Link, useBlocker, useLoaderData, useNavigate, useSearchParams, type ClientLoaderFunctionArgs } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, Card, ChoiceCard, Dialog, Field, Icon, IconTile, Segmented, Select, SettingRow, StateMessage, Switch, TextArea, TextInput, cx, useToast } from "@riwaq/ui";
import noAccess from "@riwaq/assets/illustrations/access-denied.svg";
import { failure } from "../components/problem";
import { api, type Access, type Found, type Meeting, type MeetingInput, type Repeat, type Settings, type WaitingRoom } from "../lib/api";
import { fromWallClock, localZone, wallClock, zoneName } from "../lib/time";
import { useMe } from "./layout";

export async function clientLoader({ params }: ClientLoaderFunctionArgs) {
  return { meeting: params.id ? await api.get<Meeting>(`/meetings/${params.id}`) : null };
}

type Invitee = { key: string; personId?: string; userId?: string; email?: string; name: string; detail?: string; role: "member" | "cohost"; guest: boolean };
type RepeatChoice = "never" | "daily" | "weekdays" | "weekly" | "monthly";
type Step = 1 | 2 | 3;

const LENGTHS = [15, 30, 45, 60, 90, 120, 180, 240, 480];
const TIMES = Array.from({ length: 96 }, (_, i) => `${String(Math.floor(i / 4)).padStart(2, "0")}:${String((i % 4) * 15).padStart(2, "0")}`);
const EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

const zones = (() => {
  try { return Intl.supportedValuesOf("timeZone"); } catch { return [localZone()]; }
})();

/** The next quarter hour, at least ten minutes ahead. */
function nextSlot(zone: string) {
  const at = new Date(Math.ceil((Date.now() + 10 * 60000) / (15 * 60000)) * 15 * 60000);
  return wallClock(at, zone);
}

function repeatChoice(r: Repeat | null): RepeatChoice {
  if (!r) return "never";
  if (r.freq === "weekly" && r.days?.length === 5 && [1, 2, 3, 4, 5].every((d) => r.days!.includes(d))) return "weekdays";
  return r.freq;
}

function addMonths(date: string, months: number) {
  const d = new Date(`${date}T00:00:00Z`);
  d.setUTCMonth(d.getUTCMonth() + months);
  return d.toISOString().slice(0, 10);
}

export default function Schedule() {
  const { meeting: m } = useLoaderData<typeof clientLoader>();
  const { me } = useMe();
  const { t, lang } = useI18n();
  const toast = useToast();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const occurrence = m?.repeat ? params.get("occurrence") : null;
  const rules = me.rules;

  // The form starts from the meeting being changed, or from the organization's rules.
  const startZone = m?.timeZone || localZone();
  const startAt = m?.startsAt ? wallClock(new Date(occurrence ?? m.startsAt), startZone) : nextSlot(startZone);
  const [title, setTitle] = useState(m?.title ?? "");
  const [description, setDescription] = useState(m?.description ?? "");
  const [date, setDate] = useState(startAt.date);
  const [time, setTime] = useState(startAt.time);
  const [minutes, setMinutes] = useState(m?.minutes || 30);
  const [zone, setZone] = useState(startZone);
  const [repeat, setRepeat] = useState<RepeatChoice>(repeatChoice(m?.repeat ?? null));
  const [until, setUntil] = useState(m?.repeat?.until ?? addMonths(startAt.date, Math.min(rules.repeatMonths || 3, 3)));
  const [people, setPeople] = useState<Invitee[]>(() => (m?.people ?? []).map((p) => ({
    key: p.id, personId: p.id, userId: p.userId, email: p.email, name: p.name, role: p.role, guest: p.guest,
  })));
  const [removed, setRemoved] = useState<string[]>([]);
  const allowedAccess: Access[] = (["invited_and_guests", "organization", "invited"] as Access[]).filter((a) =>
    a === "invited" || (a === "organization" ? rules.linkJoin !== "invited" : rules.linkJoin === "org_and_guests" && rules.guests));
  const [access, setAccess] = useState<Access>(m?.access ?? allowedAccess[0]!);
  const [waiting, setWaiting] = useState<WaitingRoom>(m?.waitingRoom ?? "guests");
  const [e2ee, setE2ee] = useState(m?.e2ee ?? rules.e2ee === "required");
  const [settings, setSettings] = useState<Settings>(m?.settings ?? {
    share: "everyone", chat: "everyone", reactions: true, mutedOnJoin: false, record: me.may.record, captions: rules.captions, breakout: true,
  });
  const [notify, setNotify] = useState(true);
  const [step, setStep] = useState<Step>(1);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);

  const dirty = useMemo(() => !saved && (title !== (m?.title ?? "") || description !== (m?.description ?? "") || people.length !== (m?.people.length ?? 0)
    || date !== startAt.date || time !== startAt.time || removed.length > 0), [saved, title, description, people, date, time, removed, m, startAt]);
  const blocker = useBlocker(({ currentLocation, nextLocation }) => dirty && currentLocation.pathname !== nextLocation.pathname);

  if (!m && !me.may.create) {
    return <StateMessage art={noAccess} title={t("schedule.notAllowed")}>{t("schedule.notAllowedHint")}</StateMessage>;
  }
  if (m && !m.canEdit) {
    return <StateMessage art={noAccess} title={t("schedule.cantEdit")}>{t("schedule.cantEditHint")}</StateMessage>;
  }

  const start = fromWallClock(date, time, zone);
  const end = new Date(start.getTime() + minutes * 60000);
  const lengths = LENGTHS.filter((l) => !rules.maxMinutes || l <= rules.maxMinutes);
  if (!lengths.includes(minutes)) {
    lengths.push(minutes);
    lengths.sort((a, b) => a - b);
  }
  const guests = people.filter((p) => p.guest).length;
  const guestsAllowed = rules.guests && access !== "organization";

  const errText = (field: string) => {
    const code = errors[field];
    if (!code) return null;
    const key = `schedule.err_${field.replace(".", "_")}_${code}`;
    const known = t(key);
    return known !== key ? known : t(`schedule.err_${code}`) !== `schedule.err_${code}` ? t(`schedule.err_${code}`) : t("schedule.errCheck");
  };

  const checkDetails = () => {
    const bad: Record<string, string> = {};
    if (!title.trim()) bad.title = "required";
    if (!date || !time) bad.startsAt = "required";
    else if (!occurrence && start.getTime() < Date.now() - 60000 && !m?.live) bad.startsAt = "in_past";
    if (repeat !== "never" && until && until < date) bad["repeat.until"] = "before_start";
    setErrors(bad);
    return Object.keys(bad).length === 0;
  };

  const repeatValue = (): Repeat | null => {
    if (repeat === "never") return null;
    const weekday = new Date(`${date}T12:00:00Z`).getUTCDay();
    const r: Repeat = repeat === "weekdays" ? { freq: "weekly", days: [1, 2, 3, 4, 5] } : repeat === "weekly" ? { freq: "weekly", days: [weekday] } : { freq: repeat };
    if (until) r.until = until;
    return r;
  };

  const save = async () => {
    if (!checkDetails()) { setStep(1); return; }
    setBusy(true);
    const input: MeetingInput = {
      kind: "scheduled", title: title.trim(), description, startsAt: start.toISOString(), minutes, timeZone: zone,
      repeat: repeatValue(), access, waitingRoom: waiting, e2ee, settings: e2ee ? { ...settings, record: false, captions: false } : settings,
      // People already invited come again only for their role; guests already invited are not added twice.
      invite: people.filter((p) => !p.personId || !p.guest).map((p) => (p.userId ? { userId: p.userId, role: p.role } : { email: p.email, role: "member" })),
      remove: removed, notify,
    };
    try {
      const out = m
        ? await api.patch<Meeting>(`/meetings/${m.id}`, { ...input, kind: undefined, version: m.version, occurrence })
        : await api.post<Meeting>("/meetings", input);
      setSaved(true);
      toast({ tone: "ok", text: t(m ? "schedule.savedChanges" : notify && people.length ? "schedule.scheduledSent" : "schedule.scheduled") });
      // The blocker reads `saved` on the next render, so leave after it.
      setTimeout(() => void navigate(`/meetings/${out.id}`), 0);
    } catch (err) {
      setBusy(false);
      if (err instanceof ApiError && err.status === 422 && err.problem.fields) {
        setErrors(err.problem.fields);
        const f = Object.keys(err.problem.fields);
        setStep(f.some((k) => ["title", "description", "startsAt", "minutes", "timeZone"].includes(k) || k.startsWith("repeat")) ? 1 : f.includes("invite") ? 2 : 3);
      } else if (err instanceof ApiError && err.status === 409) {
        toast({ tone: "bad", text: t("schedule.stale") });
      } else {
        toast({ tone: "bad", text: failure(t, err) });
      }
    }
  };

  const next = (e: FormEvent) => {
    e.preventDefault();
    if (step === 1 && !checkDetails()) return;
    if (step < 3 && !occurrence) setStep((step + 1) as Step);
    else void save();
  };

  const steps = occurrence ? [1] : [1, 2, 3];
  return (
    <div className="mx-auto flex max-w-[1104px] flex-col gap-16">
      <Link to={m ? `/meetings/${m.id}` : "/upcoming"} className="inline-flex items-center gap-6 self-start text-small font-medium"><Icon name="chevron-left" size={16} />{m ? t("schedule.backToMeeting") : t("nav.upcoming")}</Link>
      <header className="flex flex-wrap items-center justify-between gap-16">
        <h1 className="text-page">{t(occurrence ? "schedule.editOne" : m ? "schedule.editTitle" : "schedule.title")}</h1>
        {steps.length > 1 && (
          <ol className="flex flex-wrap gap-6">
            {steps.map((n) => (
              <li key={n}>
                <button type="button" aria-current={n === step ? "step" : undefined} onClick={() => (n < step || (n > step && checkDetails())) && setStep(n as Step)}
                  className={cx("inline-flex h-36 items-center gap-8 rounded-pill px-14 text-small font-medium", n === step ? "bg-ink text-on-dark" : "bg-surface")}>
                  {n < step ? <Icon name="circle-check" size={20} className="text-ok" /> : <span className={cx("grid size-20 place-items-center rounded-pill text-caption", n === step ? "bg-lav text-ink" : "bg-canvas")}>{n}</span>}
                  {t(`schedule.step${n}`)}
                </button>
              </li>
            ))}
          </ol>
        )}
      </header>

      <form onSubmit={next} noValidate className="flex flex-col rounded-xl bg-surface p-24">
        {step === 1 && (
          <div className="grid gap-24 lg:grid-cols-[1fr_420px]">
            <div className="flex flex-col gap-16">
              <Field label={`${t("schedule.titleLabel")} *`} error={errText("title")}>
                <TextInput value={title} maxLength={200} disabled={!!occurrence} onChange={(e) => setTitle(e.target.value)} dir="auto" />
              </Field>
              <Field label={t("schedule.description")} hint={t("schedule.descriptionHint")} error={errText("description")}>
                <TextArea value={description} maxLength={5000} rows={5} disabled={!!occurrence} onChange={(e) => setDescription(e.target.value)} dir="auto" />
              </Field>
            </div>
            <div className="grid grid-cols-[1fr_120px] content-start gap-16">
              <Field label={`${t("schedule.date")} *`} error={errText("startsAt")}>
                <TextInput type="date" value={date} onChange={(e) => setDate(e.target.value)} ltr />
              </Field>
              <Field label={t("schedule.starts")}>
                <Select value={time} onChange={(e) => setTime(e.target.value)} options={(TIMES.includes(time) ? TIMES : [time, ...TIMES]).map((v) => ({ value: v, label: v }))} dir="ltr" />
              </Field>
              <Field label={t("schedule.length")} error={errText("minutes")}>
                <Select value={String(minutes)} onChange={(e) => setMinutes(Number(e.target.value))} options={lengths.map((l) => ({ value: String(l), label: t("meeting.min", { count: l }) }))} />
              </Field>
              <Field label={t("schedule.ends")}>
                <TextInput readOnly value={wallClock(end, zone).time} ltr tabIndex={-1} />
              </Field>
              <Field className="col-span-2" label={t("schedule.timeZone")} hint={t("schedule.timeZoneHint")} error={errText("timeZone")}>
                <Select value={zone} disabled={!!occurrence} onChange={(e) => setZone(e.target.value)} options={(zones.includes(zone) ? zones : [zone, ...zones]).map((z) => ({ value: z, label: zoneName(z, start) }))} dir="ltr" />
              </Field>
              {!occurrence && (
                <Field className="col-span-2" label={t("schedule.repeats")} error={errText("repeat.freq") ?? errText("repeat.days")}>
                  <Select value={repeat} onChange={(e) => setRepeat(e.target.value as RepeatChoice)} options={(["never", "daily", "weekdays", "weekly", "monthly"] as const).map((r) => ({
                    value: r, label: r === "weekly" ? t("schedule.repeat_weekly", { day: new Intl.DateTimeFormat(lang === "ar" ? "ar" : "en-GB", { weekday: "long", timeZone: "UTC" }).format(new Date(`${date}T12:00:00Z`)) }) : t(`schedule.repeat_${r}`),
                  }))} />
                </Field>
              )}
              {!occurrence && repeat !== "never" && (
                <Field className="col-span-2" label={t("schedule.until")} hint={rules.repeatMonths ? t("schedule.untilHint", { count: rules.repeatMonths }) : undefined} error={errText("repeat.until") ?? errText("repeat.count")}>
                  <TextInput type="date" value={until} min={date} max={rules.repeatMonths ? addMonths(date, rules.repeatMonths) : undefined} onChange={(e) => setUntil(e.target.value)} ltr />
                </Field>
              )}
            </div>
          </div>
        )}

        {step === 2 && (
          <div className="grid gap-24 lg:grid-cols-[1fr_380px]">
            <div className="flex flex-col gap-12">
              <InviteSearch guestsAllowed={guestsAllowed} taken={people} error={errText("invite")}
                onAdd={(p) => { setPeople((list) => [...list, p]); setRemoved((r) => r.filter((id) => id !== p.personId)); }} />
              {people.length > 0 && (
                <ul className="flex flex-wrap gap-8">
                  {people.map((p) => (
                    <li key={p.key} className={cx("inline-flex h-34 items-center gap-8 rounded-pill ps-6 pe-8 text-small", p.guest ? "bg-blush-soft" : "bg-canvas")}>
                      {p.guest ? <Icon name="mail" size={16} className="ms-4" /> : <Avatar name={p.name} size={24} />}
                      <bdi dir={p.guest ? "ltr" : undefined}>{p.name}</bdi>
                      {p.role === "cohost" && <span className="text-caption font-medium text-violet">{t("room.role_cohost")}</span>}
                      {p.guest && <span className="text-caption text-muted">{t("details.guest")}</span>}
                      <button type="button" aria-label={t("schedule.removePerson", { name: p.name })} className="grid size-20 place-items-center rounded-pill hover:bg-surface"
                        onClick={() => { setPeople((l) => l.filter((x) => x.key !== p.key)); if (p.personId) setRemoved((r) => [...r, p.personId!]); }}>
                        <Icon name="x" size={14} />
                      </button>
                    </li>
                  ))}
                </ul>
              )}
              {people.length > 0 && (
                <p className="flex items-center gap-8 text-caption text-muted"><Icon name="info" size={14} />
                  {t("schedule.invitedCount", { count: people.length })}{guests > 0 && <> {t("schedule.guestsWait", { count: guests })}</>}
                </p>
              )}
            </div>
            <Hosts people={people} setRole={(key, role) => setPeople((l) => l.map((p) => (p.key === key ? { ...p, role } : p)))} notify={notify} setNotify={setNotify} organizer={m?.organizerName ?? me.name} />
          </div>
        )}

        {step === 3 && (
          <div className="grid gap-24 lg:grid-cols-[1fr_420px]">
            <div className="flex flex-col gap-24">
              <section className="flex flex-col gap-8">
                <h2 className="text-section">{t("schedule.whoCanJoin")}</h2>
                {(["invited_and_guests", "organization", "invited"] as Access[]).map((a) => (
                  <ChoiceCard key={a} name="access" checked={access === a} disabled={!allowedAccess.includes(a)} onChange={() => setAccess(a)}
                    title={t(`schedule.access_${a}`, { org: lang === "ar" ? me.organization.nameAr : me.organization.nameEn })}
                    hint={allowedAccess.includes(a) ? t(`schedule.access_${a}Hint`) : t("schedule.notAllowedByPolicy")} />
                ))}
                {errText("access") && <p className="text-caption text-bad">{errText("access")}</p>}
              </section>
              <section className="flex flex-col gap-8">
                <h2 className="text-section">{t("details.waitingRoom")}</h2>
                <Segmented label={t("details.waitingRoom")} value={waiting} onChange={setWaiting}
                  options={(["off", "guests", "everyone"] as WaitingRoom[]).map((v) => ({ value: v, label: t(`schedule.waiting_${v}`) }))} />
                <p className={cx("text-caption", errors.waitingRoom ? "text-bad" : "text-muted")}>{errors.waitingRoom ? t("schedule.waitingRequired") : t(`schedule.waiting_${waiting}Hint`)}</p>
              </section>
              {rules.e2ee !== "off" && (
                <section className="flex flex-col gap-8">
                  <h2 className="text-section">{t("details.security")}</h2>
                  <div className="flex items-start gap-12 rounded-lg p-16 ring-1 ring-inset ring-line">
                    <IconTile icon="lock" tone="lav" size={36} />
                    <div className="min-w-0 flex-1">
                      <p className="text-small font-medium">{t("details.e2ee")}</p>
                      <p className="text-small text-muted">{t(rules.e2ee === "required" ? "schedule.e2eeRequired" : "schedule.e2eeHint")}</p>
                      {errText("e2ee") && <p role="alert" className="text-caption text-bad">{errText("e2ee")}</p>}
                    </div>
                    <Switch checked={e2ee} disabled={rules.e2ee === "required"} label={t("details.e2ee")} onChange={setE2ee} />
                  </div>
                </section>
              )}
            </div>
            <section className="flex flex-col">
              <h2 className="mb-12 text-section">{t("schedule.during")}</h2>
              <Toggle title={t("details.sharing")} on={settings.share === "everyone"} hint={t(settings.share === "everyone" ? "details.share_everyone" : "details.share_hosts")} onChange={(v) => setSettings({ ...settings, share: v ? "everyone" : "hosts" })} />
              <Toggle title={t("details.chat")} on={settings.chat !== "off"} hint={t(`details.chat_${settings.chat}`)} onChange={(v) => setSettings({ ...settings, chat: v ? "everyone" : "off" })} />
              <Toggle title={t("schedule.reactions")} on={settings.reactions} hint={t("details.share_everyone")} onChange={(v) => setSettings({ ...settings, reactions: v })} />
              <Toggle title={t("schedule.mutedOnJoin")} on={settings.mutedOnJoin} hint={t("schedule.mutedOnJoinHint")} onChange={(v) => setSettings({ ...settings, mutedOnJoin: v })} />
              {me.may.record && <Toggle title={t("schedule.record")} on={settings.record && !e2ee} disabled={e2ee} hint={t(e2ee ? "schedule.notWithE2ee" : "details.share_hosts")} onChange={(v) => setSettings({ ...settings, record: v })} />}
              {rules.captions && <Toggle title={t("schedule.captions")} on={settings.captions && !e2ee} disabled={e2ee} hint={t(e2ee ? "schedule.notWithE2ee" : "schedule.captionsHint")} onChange={(v) => setSettings({ ...settings, captions: v })} />}
              <Toggle title={t("schedule.breakout")} on={settings.breakout} hint={t("details.share_hosts")} onChange={(v) => setSettings({ ...settings, breakout: v })} />
            </section>
          </div>
        )}

        <footer className="mt-24 flex flex-wrap justify-end gap-8 border-t border-line pt-16">
          <Button kind="ghost" onClick={() => void navigate(m ? `/meetings/${m.id}` : "/upcoming")}>{t("schedule.cancel")}</Button>
          {step > 1 && <Button kind="secondary" onClick={() => setStep((step - 1) as Step)}>{t("schedule.back")}</Button>}
          <Button type="submit" loading={busy} icon={step === 3 || occurrence ? (m ? undefined : "send") : undefined}>
            {step === 1 && !occurrence ? t("schedule.nextPeople") : step === 2 ? t("schedule.nextAccess") : m ? t("schedule.saveChanges") : t(notify && people.length ? "schedule.scheduleAndSend" : "schedule.schedule")}
          </Button>
        </footer>
      </form>

      {blocker.state === "blocked" && (
        <Dialog width={440} title={t("schedule.discardTitle")} description={t("schedule.discardHint")} onClose={() => blocker.reset()} onSubmit={() => blocker.proceed()}
          footer={<><Button kind="secondary" onClick={() => blocker.reset()}>{t("schedule.keepEditing")}</Button><Button type="submit" kind="danger">{t("schedule.discard")}</Button></>} />
      )}
    </div>
  );
}

function Toggle({ title, hint, on, disabled, onChange }: { title: string; hint: string; on: boolean; disabled?: boolean; onChange: (v: boolean) => void }) {
  return <SettingRow title={title} hint={hint}><Switch checked={on} disabled={disabled} label={title} onChange={onChange} /></SettingRow>;
}

function InviteSearch({ guestsAllowed, taken, error, onAdd }: { guestsAllowed: boolean; taken: Invitee[]; error: string | null; onAdd: (p: Invitee) => void }) {
  const { t } = useI18n();
  const [q, setQ] = useState("");
  const [found, setFound] = useState<Found[]>([]);
  const [active, setActive] = useState(0);
  const [note, setNote] = useState<string | null>(null);
  const seq = useRef(0);

  useEffect(() => {
    const term = q.trim();
    if (term.length < 2) { setFound([]); return; }
    const n = ++seq.current;
    const timer = setTimeout(() => {
      api.get<{ items: Found[] }>("/people", { q: term }).then((r) => { if (n === seq.current) { setFound(r.items); setActive(0); } }).catch(() => { if (n === seq.current) setFound([]); });
    }, 200);
    return () => clearTimeout(timer);
  }, [q]);

  const has = (p: { userId?: string; email?: string }) => taken.some((x) => (p.userId && x.userId === p.userId) || (p.email && x.email?.toLowerCase() === p.email.toLowerCase()));
  const options = found.filter((f) => !has({ userId: f.id }));
  const term = q.trim();
  const asGuest = EMAIL.test(term) && !found.some((f) => f.email?.toLowerCase() === term.toLowerCase()) && !has({ email: term });

  const pick = (f: Found) => {
    onAdd({ key: `u:${f.id}`, userId: f.id, name: f.name, email: f.email, detail: f.detail, role: "member", guest: false });
    setQ(""); setFound([]); setNote(null);
  };
  const pickGuest = () => {
    if (!guestsAllowed) { setNote(t("schedule.guestsNotAllowed")); return; }
    onAdd({ key: `g:${term.toLowerCase()}`, email: term, name: term, role: "member", guest: true });
    setQ(""); setFound([]); setNote(null);
  };
  const count = options.length + (asGuest ? 1 : 0);

  return (
    <div className="relative">
      <Field label={t("schedule.invite")} hint={note ?? t(guestsAllowed ? "schedule.inviteHint" : "schedule.inviteHintNoGuests")} error={error ?? (note && !guestsAllowed ? note : null)}>
        <TextInput value={q} role="combobox" aria-expanded={count > 0} aria-controls="invite-list" aria-autocomplete="list" autoComplete="off"
          aria-activedescendant={count > 0 ? `invite-${active}` : undefined} placeholder={t("schedule.invitePlaceholder")}
          onChange={(e) => { setQ(e.target.value); setNote(null); }}
          onKeyDown={(e) => {
            if (e.key === "ArrowDown" && count) { e.preventDefault(); setActive((active + 1) % count); }
            else if (e.key === "ArrowUp" && count) { e.preventDefault(); setActive((active - 1 + count) % count); }
            else if (e.key === "Enter") {
              e.preventDefault();
              if (active < options.length) { const f = options[active]; if (f) pick(f); }
              else if (asGuest) pickGuest();
            } else if (e.key === "Escape") setFound([]);
          }} />
      </Field>
      {count > 0 && (
        <ul id="invite-list" role="listbox" className="absolute inset-x-0 top-[76px] z-20 flex flex-col rounded-lg bg-surface p-6 shadow-pop ring-1 ring-line">
          {options.map((f, i) => (
            <li key={f.id} id={`invite-${i}`} role="option" aria-selected={i === active} onMouseDown={(e) => { e.preventDefault(); pick(f); }}
              className={cx("flex cursor-pointer items-center gap-12 rounded-md px-10 py-8", i === active && "bg-canvas")}>
              <Avatar name={f.name} size={32} />
              <span className="min-w-0 flex-1"><span className="block truncate text-small font-medium"><bdi>{f.name}</bdi></span>{f.detail && <span className="block truncate text-caption text-muted"><bdi>{f.detail}</bdi></span>}</span>
              {f.email && <span className="truncate text-caption text-muted" dir="ltr">{f.email}</span>}
            </li>
          ))}
          {asGuest && (
            <li id={`invite-${options.length}`} role="option" aria-selected={active === options.length} onMouseDown={(e) => { e.preventDefault(); pickGuest(); }}
              className={cx("flex cursor-pointer items-center gap-12 rounded-md px-10 py-8", active === options.length && "bg-canvas")}>
              <IconTile icon="mail" tone="blush" size={32} />
              <span className="min-w-0 flex-1 text-small"><bdi dir="ltr">{term}</bdi> <span className="text-caption text-muted">{t("schedule.asGuest")}</span></span>
            </li>
          )}
        </ul>
      )}
    </div>
  );
}

function Hosts({ people, setRole, notify, setNotify, organizer }: { people: Invitee[]; setRole: (key: string, role: "member" | "cohost") => void; notify: boolean; setNotify: (v: boolean) => void; organizer: string }) {
  const { t } = useI18n();
  const [adding, setAdding] = useState(false);
  const cohosts = people.filter((p) => p.role === "cohost");
  const candidates = people.filter((p) => p.role !== "cohost" && !p.guest);
  return (
    <aside className="flex flex-col gap-12">
      <h2 className="text-section">{t("schedule.hosts")}</h2>
      <p className="text-small text-muted">{t("schedule.hostsHint")}</p>
      <Card>
        <ul className="flex flex-col divide-y divide-line">
          <li className="flex items-center gap-12 py-10">
            <Avatar name={organizer} size={36} />
            <span className="min-w-0 flex-1"><span className="block truncate text-small font-medium"><bdi>{organizer}</bdi></span><span className="text-caption text-muted">{t("schedule.organizerAndHost")}</span></span>
            <span className="rounded-pill bg-ink px-8 py-2 text-caption text-on-dark">{t("room.role_host")}</span>
          </li>
          {cohosts.map((p) => (
            <li key={p.key} className="flex items-center gap-12 py-10">
              <Avatar name={p.name} size={36} />
              <span className="min-w-0 flex-1"><span className="block truncate text-small font-medium"><bdi>{p.name}</bdi></span><span className="text-caption text-muted">{t("room.role_cohost")}</span></span>
              <Button kind="ghost" onClick={() => setRole(p.key, "member")}>{t("schedule.removeCohost")}</Button>
            </li>
          ))}
        </ul>
      </Card>
      {adding ? (
        <Field label={t("schedule.addCohost")}>
          <Select value="" onChange={(e) => { if (e.target.value) setRole(e.target.value, "cohost"); setAdding(false); }}
            options={[{ value: "", label: t("schedule.choosePerson") }, ...candidates.map((p) => ({ value: p.key, label: p.name }))]} />
        </Field>
      ) : (
        <Button kind="secondary" icon="user-plus" disabled={candidates.length === 0} onClick={() => setAdding(true)} className="self-start">{t("schedule.addCohost")}</Button>
      )}
      {candidates.length === 0 && cohosts.length === 0 && <p className="text-caption text-muted">{t("schedule.inviteFirst")}</p>}
      <div className="mt-8 border-t border-line pt-16">
        <SettingRow title={t("schedule.emailInvitations")} hint={t("schedule.emailInvitationsHint")}>
          <Switch checked={notify} label={t("schedule.emailInvitations")} onChange={setNotify} />
        </SettingRow>
      </div>
    </aside>
  );
}
