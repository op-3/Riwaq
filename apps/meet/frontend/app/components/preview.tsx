import { useEffect, useRef } from "react";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, Dialog, Field, Icon, Select, cx, type IconName } from "@riwaq/ui";
import { useLevel, type LocalMedia } from "../lib/devices";

/** A track in a video element. Remote video is not mirrored; one's own camera is, as a mirror would show it. */
export function Video({ track, mirror, className, fit = "cover" }: { track: MediaStreamTrack | null | undefined; mirror?: boolean; className?: string; fit?: "cover" | "contain" }) {
  const ref = useRef<HTMLVideoElement>(null);
  useEffect(() => {
    const v = ref.current;
    if (!v) return;
    v.srcObject = track ? new MediaStream([track]) : null;
  }, [track]);
  return <video ref={ref} autoPlay playsInline muted className={cx("size-full", fit === "cover" ? "object-cover" : "object-contain", mirror && "-scale-x-100", className)} />;
}

/** The microphone's level as a row of bars. */
export function Meter({ track, bars = 22 }: { track: MediaStreamTrack | null; bars?: number }) {
  const { t } = useI18n();
  const level = useLevel(track);
  const lit = Math.round(level * bars);
  return (
    <span role="meter" aria-label={t("devices.level")} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(level * 100)}
      className="inline-flex h-26 items-center gap-2 rounded-pill bg-ink/70 px-10" dir="ltr">
      <Icon name="mic" size={14} className="me-4 text-on-dark" />
      {Array.from({ length: bars }, (_, i) => <span key={i} className={cx("h-12 w-4 rounded-pill", i < lit ? "bg-ok-dot" : "bg-on-dark/80")} />)}
    </span>
  );
}

export function RoundToggle({ on, icon, offIcon, label, onClick, danger }: { on: boolean; icon: IconName; offIcon: IconName; label: string; onClick: () => void; danger?: boolean }) {
  return (
    <button type="button" aria-pressed={on} aria-label={label} title={label} onClick={onClick}
      className={cx("flex size-48 items-center justify-center rounded-pill", on ? "bg-ink/75 text-on-dark hover:bg-ink" : danger ? "bg-bad text-on-dark" : "bg-surface text-text")}>
      <Icon name={on ? icon : offIcon} size={20} />
    </button>
  );
}

/** The pre-join tile: one's own camera, name, microphone level, and the device controls. */
export function Preview({ label, media, mirror = true, onToggle, onDevices, onBackground, compact }: { onBackground?: () => void; label: string; media: LocalMedia; mirror?: boolean; onToggle: (k: "mic" | "cam") => void; onDevices: () => void; compact?: boolean }) {
  const { t } = useI18n();
  return (
    <div className={cx("relative overflow-hidden rounded-xl bg-lav", compact ? "aspect-video w-full max-w-360" : "aspect-video w-full")}>
      {media.cam && media.camOn ? <Video track={media.cam} mirror={mirror} /> : (
        <div className="flex size-full flex-col items-center justify-center gap-10 text-center">
          <Avatar name={label || "?"} size={compact ? 64 : 96} />
          <p className="text-small text-muted">{media.camProblem ? t(`devices.cam_${media.camProblem}`) : media.camOn ? t("devices.camOpening") : t("devices.camOff")}</p>
        </div>
      )}
      {label && <span className="absolute start-14 top-14 max-w-[60%] truncate rounded-pill bg-ink/70 px-10 py-4 text-caption text-on-dark"><bdi>{label}</bdi></span>}
      {!compact && media.micOn && <span className="absolute end-14 top-14"><Meter track={media.mic} /></span>}
      <div className="absolute inset-x-0 bottom-14 flex justify-center gap-10">
        <RoundToggle on={media.micOn} icon="mic" offIcon="mic-off" danger label={media.micOn ? t("devices.micOff") : t("devices.micOn")} onClick={() => onToggle("mic")} />
        <RoundToggle on={media.camOn} icon="video" offIcon="video-off" danger label={media.camOn ? t("devices.turnCamOff") : t("devices.turnCamOn")} onClick={() => onToggle("cam")} />
        {onBackground && <button type="button" aria-label={t("background.title")} title={t("background.title")} aria-pressed={!!media.backdrop} onClick={onBackground}
          className={cx("flex size-48 items-center justify-center rounded-pill", media.backdrop ? "bg-lav text-ink" : "bg-ink/75 text-on-dark hover:bg-ink")}><Icon name="image" size={20} /></button>}
        <button type="button" aria-label={t("devices.settings")} title={t("devices.settings")} onClick={onDevices}
          className="flex size-48 items-center justify-center rounded-pill bg-ink/75 text-on-dark hover:bg-ink"><Icon name="settings" size={20} /></button>
      </div>
    </div>
  );
}

/** Choose the microphone, camera and speaker. Speakers can be chosen only where the browser allows it. */
export function DeviceDialog({ media, choose, onClose }: { media: LocalMedia; choose: (k: "mic" | "cam" | "speaker", id: string) => unknown; onClose: () => void }) {
  const { t } = useI18n();
  const of = (kind: MediaDeviceKind) => media.devices.filter((d) => d.kind === kind && d.deviceId)
    .map((d, i) => ({ value: d.deviceId, label: d.label || t("devices.unnamed", { count: i + 1 }) }));
  const mics = of("audioinput"), cams = of("videoinput"), speakers = of("audiooutput");
  const canChooseSpeaker = typeof HTMLMediaElement !== "undefined" && "setSinkId" in HTMLMediaElement.prototype;
  const current = (id: string, list: { value: string }[]) => (list.some((o) => o.value === id) ? id : list[0]?.value ?? "");
  return (
    <Dialog width={520} icon="settings" title={t("devices.title")} onClose={onClose} footer={<Button onClick={onClose}>{t("devices.done")}</Button>}>
      <Field label={t("devices.microphone")}>
        {mics.length ? <Select options={mics} value={current(media.micId, mics)} onChange={(e) => void choose("mic", e.target.value)} /> : <p className="text-small text-muted">{t("devices.noneFound")}</p>}
      </Field>
      {media.micOn && <Meter track={media.mic} bars={30} />}
      <Field label={t("devices.camera")}>
        {cams.length ? <Select options={cams} value={current(media.camId, cams)} onChange={(e) => void choose("cam", e.target.value)} /> : <p className="text-small text-muted">{t("devices.noneFound")}</p>}
      </Field>
      {canChooseSpeaker && speakers.length > 0 && (
        <Field label={t("devices.speaker")}>
          <Select options={speakers} value={current(media.speakerId, speakers)} onChange={(e) => void choose("speaker", e.target.value)} />
        </Field>
      )}
    </Dialog>
  );
}
