// Recording in the meeting: the pill everyone sees, the dialogs to start and stop it, the notice to the others, and
// what the page says when it stops by itself. The room decides who may record and tells everyone (see the server's
// live/recording.go); these only show it.

import { useEffect, useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Dialog, Icon } from "@riwaq/ui";
import { api, type Door, type RecordingSpace } from "../lib/api";

/** The room's recording, as every page in it sees it. */
export type RecordingState = { state: "" | "starting" | "recording" | "interrupted"; by?: string; since?: number };

/** Reasons a recording stopped that are a problem (the rest: someone stopped it, or the meeting ended). */
const PROBLEMS = new Set(["failed", "partial", "recorder_unavailable", "recorder_failed", "server_cant_record", "server_gone", "interrupted", "empty", "limit_reached"]);
export const isProblem = (reason?: string) => !!reason && PROBLEMS.has(reason);

function useNow(every: number) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => { const i = setInterval(() => setNow(Date.now()), every); return () => clearInterval(i); }, [every]);
  return now;
}

const mmss = (ms: number) => {
  const s = Math.max(0, Math.floor(ms / 1000));
  const parts = s >= 3600 ? [Math.floor(s / 3600), Math.floor(s / 60) % 60, s % 60] : [Math.floor(s / 60), s % 60];
  return parts.map((n, i) => (i === 0 ? String(n) : String(n).padStart(2, "0"))).join(":");
};

/** In the top bar while the meeting is recorded: starting, recording with its length, or paused while the meeting moves. */
export function RecordingPill({ rec }: { rec: RecordingState }) {
  const { t } = useI18n();
  const now = useNow(1000);
  if (!rec.state) return null;
  const starting = rec.state === "starting";
  return (
    <span role="status" className={rec.state === "interrupted" ? "flex items-center gap-6 rounded-pill bg-warn-bg px-12 py-4 text-warn" : "flex items-center gap-6 rounded-pill bg-bad px-12 py-4 text-on-dark"}>
      <Icon name={starting ? "loader-circle" : "circle-dot"} size={16} className={starting ? "animate-spin" : undefined} />
      {starting ? t("rec.starting") : rec.state === "interrupted" ? t("rec.interrupted") : <>{t("rec.recording")} · <span dir="ltr">{mmss(now - (rec.since ?? now))}</span></>}
    </span>
  );
}

/** Whether this person may start or stop the meeting's recording, as the door said; the room checks again. */
export const mayRecord = (door: Door, runs: boolean) => !!door.recording && (door.recording.me || (door.recording.hosts && runs));

/** "Start recording?": where the file goes, who can open it, how long it is kept, and (for the organizer) the space left. */
export function StartRecording({ door, onClose, onStart }: { door: Door; onClose: () => void; onStart: () => void }) {
  const { t, format } = useI18n();
  const rec = door.recording!;
  const organizer = door.as === "organizer";
  const [space, setSpace] = useState<RecordingSpace | null | "unknown">(null);
  useEffect(() => {
    if (!organizer || !door.meetingId) return;
    api.get<RecordingSpace>(`/meetings/${door.meetingId}/recording-space`).then(setSpace, () => setSpace("unknown"));
  }, [organizer, door.meetingId]);
  let spaceText = "";
  if (space === "unknown") spaceText = t("rec.spaceUnknown");
  else if (space?.organizationFull) spaceText = t("rec.orgFull");
  else if (space && space.quota === null) spaceText = t("rec.noLimit");
  else if (space && space.quota !== null) {
    const left = format.bytes(Math.max(0, space.quota - space.used));
    spaceText = space.hours === null ? t("rec.spaceLeft", { left, total: format.bytes(space.quota) })
      : t("rec.spaceLeftHours", { left, total: format.bytes(space.quota), count: Math.floor(space.hours) });
  }
  const full = space !== null && space !== "unknown" && (space.organizationFull || (space.quota !== null && space.used >= space.quota));
  return (
    <Dialog width={520} tone="bad" icon="circle-dot" title={t("rec.startTitle")} description={t("rec.startHint")} onClose={onClose}
      onSubmit={() => { if (!full) onStart(); }}
      footer={<><Button kind="secondary" onClick={onClose}>{t("room.cancel")}</Button><Button type="submit" kind="danger" icon="circle-dot" disabled={full}>{t("rec.start")}</Button></>}>
      <dl className="grid grid-cols-[auto_1fr] gap-x-24 gap-y-12 text-small">
        <dt className="text-muted">{t("rec.savedTo")}</dt>
        <dd className="font-medium"><bdi>{organizer ? t("rec.myFolder") : t("rec.theirFolder", { name: door.organizerName ?? "" })}</bdi></dd>
        <dt className="text-muted">{t("rec.whoOpens")}</dt>
        <dd className="font-medium">{t(`rec.access_${rec.access}`)}</dd>
        <dt className="text-muted">{t("rec.keptFor")}</dt>
        <dd className="font-medium">{rec.months > 0 ? t("rec.months", { count: rec.months }) : t("rec.untilDeleted")}</dd>
        {organizer && <>
          <dt className="text-muted">{t("rec.space")}</dt>
          <dd className={full ? "font-medium text-bad" : "font-medium"}>{space === null ? t("rec.spaceChecking") : spaceText}</dd>
        </>}
      </dl>
      <p className="mt-16 text-caption text-muted">{t("rec.notRecorded")}</p>
    </Dialog>
  );
}

/** "Stop recording?", with how long it has run. */
export function StopRecording({ rec, onClose, onStop }: { rec: RecordingState; onClose: () => void; onStop: () => void }) {
  const { t } = useI18n();
  const minutes = Math.max(1, Math.round((Date.now() - (rec.since ?? Date.now())) / 60000));
  return (
    <Dialog width={440} icon="square" title={t("rec.stopTitle")} description={t("rec.stopHint", { count: minutes })} onClose={onClose} onSubmit={onStop}
      footer={<><Button kind="secondary" onClick={onClose}>{t("rec.keep")}</Button><Button type="submit" icon="square">{t("rec.stop")}</Button></>} />
  );
}

/** Told once to everyone else when recording starts, and to someone who joins while it runs. */
export function RecordedNotice({ by, onLeave, onClose }: { by?: string; onLeave: () => void; onClose: () => void }) {
  const { t } = useI18n();
  return (
    <Dialog width={440} tone="bad" icon="circle-dot" title={t("rec.noticeTitle")}
      description={<>{by ? <bdi>{t("rec.noticeBy", { name: by })}</bdi> : t("rec.noticeSomeone")} {t("rec.noticeHint")}</>} onClose={onClose} onSubmit={onClose}
      footer={<><Button kind="secondary" onClick={onLeave}>{t("rec.leave")}</Button><Button type="submit" autoFocus>{t("rec.gotIt")}</Button></>} />
  );
}

/** When a recording stopped by itself: why, that what was recorded is kept, and a way to start again. */
export function RecordingProblem({ reason, onRetry, onClose }: { reason: string; onRetry?: () => void; onClose: () => void }) {
  const { t } = useI18n();
  const key = `rec.problem_${reason}`;
  return (
    <div role="alert" className="flex max-w-720 items-center gap-12 rounded-pill bg-bad-bg py-6 ps-16 pe-6 text-small text-bad">
      <Icon name="circle-alert" size={18} />
      <span className="min-w-0 flex-1">{t(key) === key ? t("rec.problem_failed") : t(key)}</span>
      {onRetry && <Button kind="secondary" onClick={onRetry}>{t("rec.tryAgain")}</Button>}
      <button type="button" onClick={onClose} aria-label={t("ui.close")} className="flex size-32 items-center justify-center rounded-pill hover:bg-surface/60"><Icon name="x" size={16} /></button>
    </div>
  );
}
