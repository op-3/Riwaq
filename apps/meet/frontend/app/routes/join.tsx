import mark from "@riwaq/assets/brand/logo/riwaq-mark-dark.svg";
import denied from "@riwaq/assets/illustrations/access-denied.svg";
import offline from "@riwaq/assets/illustrations/no-connection.svg";
import noResults from "@riwaq/assets/illustrations/no-results.svg";
import clockArt from "@riwaq/assets/illustrations/session-expired.svg";
import lockArt from "@riwaq/assets/illustrations/private-files.svg";
import { lazy, Suspense, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { Link, useLoaderData, useParams, useRevalidator } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, ButtonLink, Field, Icon, IconTile, Spinner, StateMessage, TextInput, cx, useToast } from "@riwaq/ui";
import { DeviceDialog, Preview } from "../components/preview";
import { BackgroundDialog, canReplace } from "../components/background";
import { failure } from "../components/problem";
import { api, cleanCode, door, signIn, type Door, type Preferences } from "../lib/api";
import { useLocalMedia } from "../lib/devices";
import { canEncrypt } from "../lib/support";
import { clock, dayKey, shortDay } from "../lib/time";

// The meeting itself loads only for someone who goes in.
const Room = lazy(() => import("../components/room"));

export async function clientLoader({ params }: { params: { code?: string } }) {
  const code = cleanCode(params.code ?? "");
  if (!code) return { door: null, prefs: null };
  let d: Door;
  try {
    d = await door.get<Door>(`/${code}`);
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) return { door: null, prefs: null };
    throw err;
  }
  // Someone signed in comes with their own choices; a guest with the defaults.
  const member = d.as === "organizer" || d.as === "cohost" || d.as === "member";
  const prefs = member ? await api.get<Preferences>("/preferences").catch(() => null) : null;
  return { door: d, prefs };
}

export default function Join() {
  const { door: d, prefs } = useLoaderData<typeof clientLoader>();
  if (!d) return <Page><Gone reason="not_found" /></Page>;
  if (d.state === "refused") return <Page door={d}><Gone reason={d.reason ?? "not_found"} /></Page>;
  if (d.e2ee && !canEncrypt()) return <Page door={d}><CantEncrypt code={d.code} /></Page>;
  if (d.state === "sign_in" && !d.guests) return <Page door={d}><SignInToJoin door={d} /></Page>;
  return <Lobby door={d} prefs={prefs} />;
}

/** The page around the door: Riwaq Meet, and who is signed in or the way to sign in. */
function Page({ door: d, children }: { door?: Door; children: ReactNode }) {
  const { t } = useI18n();
  const { code } = useParams();
  const signedIn = d && d.as !== "signed_out" && d.as !== "guest";
  return (
    <div className="flex min-h-dvh flex-col bg-canvas">
      <header className="flex h-56 items-center justify-between px-16 md:px-32">
        <Link to="/" className="flex items-center gap-10 text-body font-medium"><img src={mark} alt="" width={30} height={30} />{t("brand.product")}</Link>
        {signedIn ? (
          <span className="flex items-center gap-8 text-small text-muted"><Avatar name={d.name ?? ""} size={30} /><bdi>{d.name}</bdi></span>
        ) : (
          <Button kind="secondary" icon="log-in" onClick={() => signIn(`/${code}`)}>{t("join.signIn")}</Button>
        )}
      </header>
      <main id="main" className="flex flex-1 flex-col items-center justify-center px-16 pb-48">{children}</main>
    </div>
  );
}

const GONE: Record<string, { art: string; key: string }> = {
  not_found: { art: noResults, key: "notFound" }, cancelled: { art: noResults, key: "notFound" },
  ended: { art: clockArt, key: "ended" }, guests_not_allowed: { art: denied, key: "guestsNotAllowed" },
  invited_only: { art: denied, key: "invitedOnly" }, no_access: { art: denied, key: "noAccess" },
  locked: { art: lockArt, key: "locked" }, full: { art: denied, key: "full" }, removed: { art: denied, key: "removed" },
  no_e2ee: { art: lockArt, key: "noE2ee" }, encryption_failed: { art: lockArt, key: "encryptionFailed" }, connection_lost: { art: offline, key: "connectionLost" },
  signed_out: { art: denied, key: "signedOut" }, denied: { art: denied, key: "denied" }, ended_by_host: { art: clockArt, key: "endedByHost" }, time_limit: { art: clockArt, key: "timeLimit" },
};

/** A meeting the visitor can't go into, and why. */
export function Gone({ reason, again, againLabel }: { reason: string; again?: () => void; againLabel?: string }) {
  const { t } = useI18n();
  const g = GONE[reason] ?? GONE.not_found!;
  return (
    <StateMessage page art={g.art} title={t(`gone.${g.key}`)}
      actions={<>{again && <Button kind="secondary" icon="rotate-ccw" onClick={again}>{againLabel ?? t("join.askAgain")}</Button>}<ButtonLink to="/">{t("join.backToMeet")}</ButtonLink></>}>
      {t(`gone.${g.key}Hint`)}
    </StateMessage>
  );
}

function SignInToJoin({ door: d }: { door: Door }) {
  const { t } = useI18n();
  return (
    <div className="flex max-w-420 flex-col items-center text-center">
      <IconTile icon="log-in" size={56} />
      <h1 className="mt-20 text-section">{t("join.signInTitle")}</h1>
      {d.title && <p className="mt-6 text-body"><bdi>{d.title}</bdi></p>}
      <p className="mt-6 text-body text-muted">{t("join.signInHint")}</p>
      <Button className="mt-20" icon="log-in" onClick={() => signIn(`/${d.code}`)}>{t("join.signIn")}</Button>
    </div>
  );
}

/** The meeting is encrypted end to end and this browser can't do that: said before anyone is asked for a camera. */
function CantEncrypt({ code }: { code: string }) {
  const { t } = useI18n();
  const toast = useToast();
  const copy = async () => {
    try { await navigator.clipboard.writeText(`${location.origin}${import.meta.env.BASE_URL}${code}`); toast({ tone: "ok", text: t("meeting.copied") }); } catch { /* the address bar has it */ }
  };
  return (
    <div className="flex max-w-420 flex-col items-center text-center">
      <IconTile icon="lock-keyhole" size={56} />
      <h1 className="mt-20 text-section">{t("join.cantEncrypt")}</h1>
      <p className="mt-6 text-body text-muted">{t("join.cantEncryptHint")}</p>
      <Button className="mt-20" kind="secondary" icon="copy" onClick={() => void copy()}>{t("join.copyLink")}</Button>
    </div>
  );
}

function When({ door: d }: { door: Door }) {
  const { t, lang } = useI18n();
  if (!d.startsAt) return d.organizerName ? <bdi>{t("join.organizedBy", { name: d.organizerName })}</bdi> : null;
  const start = new Date(d.startsAt);
  const end = new Date(start.getTime() + (d.minutes ?? 0) * 60000);
  const day = dayKey(start) === dayKey(new Date()) ? t("join.today") : shortDay(lang, start);
  return (
    <>
      <bdi>{day}</bdi>, <span dir="ltr">{clock(lang, start)}–{clock(lang, end)}</span>
      {d.organizerName && <> · <bdi>{t("join.organizedBy", { name: d.organizerName })}</bdi></>}
    </>
  );
}

/** Before going in: the camera and microphone, the name for a guest, and Join now or Ask to join. */
function Lobby({ door: d, prefs }: { door: Door; prefs: Preferences | null }) {
  const { t } = useI18n();
  const { revalidate } = useRevalidator();
  const backdrops = !!d.media?.backgrounds && canReplace();
  const { media, toggle, choose, setBackdrop } = useLocalMedia({ mic: !d.settings.mutedOnJoin && !prefs?.micOff, cam: !prefs?.cameraOff,
    noise: (d.media?.noise ?? true) && (prefs?.noiseFilter ?? true), height: d.media?.cameraHeight, backdrops, blur: prefs?.blur });
  const mirror = prefs?.mirror ?? true;
  const [devicesOpen, setDevicesOpen] = useState(false);
  const [behindOpen, setBehindOpen] = useState(false);
  const [name, setName] = useState("");
  const [nameBad, setNameBad] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [inside, setInside] = useState(false);
  const [left, setLeft] = useState<string | null>(null);
  const guest = d.state === "sign_in";
  const asks = d.state === "waiting_room" || guest;

  // Someone who left can't open the camera again by accident: the page shows what happened instead.
  if (left) return <Page door={d}><Left reason={left} again={() => { setLeft(null); revalidate(); }} /></Page>;

  if (inside)
    return (
      <Suspense fallback={<div className="flex min-h-dvh items-center justify-center bg-ink text-on-dark"><Spinner size={28} /></div>}>
        <Room door={d} media={media} mirror={mirror} toggle={toggle} choose={choose} setBackdrop={setBackdrop} prefs={prefs} onLeave={(why) => { setInside(false); setLeft(why); }} />
      </Suspense>
    );

  const go = async (e?: FormEvent) => {
    e?.preventDefault();
    setError("");
    if (guest) {
      if (!name.trim()) return setNameBad(true);
      setBusy(true);
      try {
        await door.post(`/${d.code}/guest`, { name: name.trim() });
      } catch (err) {
        setBusy(false);
        return setError(err instanceof ApiError && err.status === 422 ? t("join.nameBad") : failure(t, err));
      }
    }
    setBusy(false);
    setInside(true);
  };

  const present = d.present?.length ? d.present : null;
  return (
    <Page door={d}>
      <div className="grid w-full max-w-[1160px] items-center gap-32 lg:grid-cols-[720px_1fr]">
        <Preview label={guest ? (name.trim() || t("join.guest")) : (d.name ?? "")} media={media} mirror={mirror} onToggle={(k) => void toggle(k)} onDevices={() => setDevicesOpen(true)} onBackground={backdrops ? () => setBehindOpen(true) : undefined} />
        <form onSubmit={(e) => void go(e)} className="flex max-w-420 flex-col gap-14">
          <h1 className="text-page"><bdi>{d.title}</bdi></h1>
          <p className="text-small text-muted"><When door={d} /></p>
          {d.e2ee && <p className="flex items-center gap-8 text-small"><Icon name="lock-keyhole" size={16} />{t("join.e2ee")}</p>}
          {guest ? (
            <>
              <Field label={t("join.yourName")} error={nameBad ? t("join.nameMissing") : null}>
                <TextInput autoFocus value={name} maxLength={80} placeholder={t("join.namePlaceholder")} autoComplete="name"
                  onChange={(e) => { setName(e.target.value); setNameBad(false); }} />
              </Field>
              <p className="text-small text-muted">{t("join.guestHint")}</p>
            </>
          ) : present ? (
            <p className="text-small"><bdi>{t(present.length === 1 ? "join.presentOne" : "join.presentMany", { a: present[0]!, b: present[1] ?? "", count: Math.max(0, d.people - present.length) })}</bdi></p>
          ) : d.people > 0 ? (
            <p className="text-small text-muted">{t("join.peopleIn", { count: d.people })}</p>
          ) : (
            <p className="text-small text-muted">{t(d.state === "waiting_host" ? "join.hostNotHere" : "join.nobodyYet")}</p>
          )}
          <div className="flex flex-wrap gap-8">
            <Button type="submit" icon={asks ? "door-open" : "video"} loading={busy} disabled={media.asking} className="min-w-200">
              {asks ? t("join.ask") : t("join.now")}
            </Button>
          </div>
          {error && <p role="alert" className="text-small text-bad">{error}</p>}
          {(media.micProblem || media.camProblem) && <DeviceNote problem={media.camProblem ?? media.micProblem!} />}
        </form>
      </div>
      {devicesOpen && <DeviceDialog media={media} choose={choose} onClose={() => setDevicesOpen(false)} />}
      {behindOpen && <BackgroundDialog media={media} mirror={mirror} onPick={setBackdrop} onClose={() => setBehindOpen(false)} />}
    </Page>
  );
}

function DeviceNote({ problem }: { problem: string }) {
  const { t } = useI18n();
  return <p role="status" className={cx("rounded-md px-14 py-10 text-small", problem === "blocked" ? "bg-warn-bg text-warn" : "bg-subtle")}>{t(`devices.${problem}`)}</p>;
}

/** After the meeting: left, removed, ended, or refused at the door. */
function Left({ reason, again }: { reason: string; again: () => void }) {
  const { t } = useI18n();
  if (reason === "left")
    return (
      <StateMessage page art={clockArt} title={t("join.youLeft")} actions={<><Button kind="secondary" icon="rotate-ccw" onClick={again}>{t("join.rejoin")}</Button><ButtonLink to="/">{t("join.backToMeet")}</ButtonLink></>}>
        {t("join.youLeftHint")}
      </StateMessage>
    );
  return <Gone reason={reason} again={["denied", "connection_lost", "encryption_failed"].includes(reason) ? again : undefined}
    againLabel={reason === "denied" ? undefined : t("join.rejoin")} />;
}
