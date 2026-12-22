import { useCallback, useEffect, useRef, useState } from "react";

/** Why a device is not available: the person or the browser said no, another app holds it, or there is none. */
export type DeviceProblem = "blocked" | "in_use" | "none" | "failed";

export type LocalMedia = {
  mic: MediaStreamTrack | null;
  cam: MediaStreamTrack | null;
  micOn: boolean;
  camOn: boolean;
  micProblem?: DeviceProblem;
  camProblem?: DeviceProblem;
  /** Asking the browser for permission: it shows its own prompt. */
  asking: boolean;
  devices: MediaDeviceInfo[];
  micId: string;
  camId: string;
  speakerId: string;
};

type Kind = "mic" | "cam";

const problem = (e: unknown): DeviceProblem => {
  const name = e instanceof DOMException ? e.name : "";
  if (name === "NotAllowedError" || name === "SecurityError") return "blocked";
  if (name === "NotReadableError" || name === "AbortError") return "in_use";
  if (name === "NotFoundError" || name === "OverconstrainedError") return "none";
  return "failed";
};

const VIDEO: MediaTrackConstraints = { width: { ideal: 1280 }, height: { ideal: 720 }, frameRate: { ideal: 30, max: 30 } };
const AUDIO: MediaTrackConstraints = { echoCancellation: true, autoGainControl: true };

/**
 * This device's camera and microphone. A device that is turned off is stopped, not only muted, so its light goes
 * off; turning it on asks for it again. Choices of device are kept in this browser.
 */
export function useLocalMedia(initial: { mic: boolean; cam: boolean; noise: boolean }) {
  const [m, setM] = useState<LocalMedia>(() => ({
    mic: null, cam: null, micOn: initial.mic, camOn: initial.cam, asking: false, devices: [],
    micId: localStorage.getItem("riwaq.meet.mic") ?? "", camId: localStorage.getItem("riwaq.meet.cam") ?? "",
    speakerId: localStorage.getItem("riwaq.meet.speaker") ?? "",
  }));
  const ref = useRef(m);
  ref.current = m;

  const list = useCallback(async () => {
    const devices = await navigator.mediaDevices.enumerateDevices().catch(() => []);
    setM((x) => ({ ...x, devices }));
  }, []);

  // What is open or being opened now, outside React's state: an answer from the browser that comes after the device
  // was turned off, or asked for again, is for nobody, and its light must go off.
  const opened = useRef({ mic: { turn: 0, track: null as MediaStreamTrack | null, lost: -Infinity }, cam: { turn: 0, track: null as MediaStreamTrack | null, lost: -Infinity } });
  const waiting = useRef(0);

  const close = useCallback((kind: Kind) => {
    const o = opened.current[kind];
    o.turn++;
    o.track?.stop();
    o.track = null;
  }, []);

  const open = useCallback(async (kind: Kind, deviceId: string): Promise<MediaStreamTrack | null> => {
    const o = opened.current[kind];
    const turn = ++o.turn;
    const want = kind === "mic"
      ? { audio: { ...AUDIO, noiseSuppression: initial.noise, ...(deviceId ? { deviceId: { exact: deviceId } } : {}) } }
      : { video: { ...VIDEO, ...(deviceId ? { deviceId: { exact: deviceId } } : {}) } };
    waiting.current++;
    setM((x) => ({ ...x, asking: true }));
    try {
      const s = await navigator.mediaDevices.getUserMedia(want);
      const track = s.getTracks()[0]!;
      if (turn !== o.turn) {
        track.stop();
        return null;
      }
      o.track?.stop();
      o.track = track;
      // The browser ended it (unplugged, its driver restarted, another app took it): opened again once; if it ends
      // again soon after, or can't be opened, it is shown as off, never as a frozen picture that others don't see.
      track.addEventListener("ended", () => {
        if (o.track !== track) return;
        close(kind);
        const again = performance.now() - o.lost > 10_000;
        o.lost = performance.now();
        setM((x) => (kind === "mic" ? { ...x, mic: null, ...(again ? {} : { micOn: false, micProblem: "failed" }) } : { ...x, cam: null, ...(again ? {} : { camOn: false, camProblem: "failed" }) }));
        // Not at once: a device that reconnects is missing from the browser's list for about half a second.
        const now = o.turn;
        if (again) setTimeout(() => { if (o.turn === now) void open(kind, deviceId); }, 1000);
      });
      setM((x) => (kind === "mic" ? { ...x, mic: track, micProblem: undefined } : { ...x, cam: track, camProblem: undefined }));
      void list(); // labels are readable once permission is given
      return track;
    } catch (e) {
      if (turn !== o.turn) return null;
      // A remembered device that is gone: try the default one.
      if (deviceId && e instanceof DOMException && e.name === "OverconstrainedError") return open(kind, "");
      setM((x) => (kind === "mic" ? { ...x, micOn: false, micProblem: problem(e) } : { ...x, camOn: false, camProblem: problem(e) }));
      return null;
    } finally {
      const asking = --waiting.current > 0;
      setM((x) => ({ ...x, asking }));
    }
  }, [close, list, initial.noise]);

  // The first look: what was on at the start.
  useEffect(() => {
    const x = ref.current;
    if (x.micOn) void open("mic", x.micId);
    if (x.camOn) void open("cam", x.camId);
    void list();
    navigator.mediaDevices?.addEventListener?.("devicechange", list);
    return () => navigator.mediaDevices?.removeEventListener?.("devicechange", list);
  }, [open, list]);

  // Everything stops when the page goes.
  useEffect(() => () => { close("mic"); close("cam"); }, [close]);

  const toggle = useCallback(async (kind: "mic" | "cam") => {
    const x = ref.current;
    const on = kind === "mic" ? x.micOn : x.camOn;
    if (on) {
      close(kind);
      setM((y) => (kind === "mic" ? { ...y, micOn: false, mic: null } : { ...y, camOn: false, cam: null }));
      return null;
    }
    setM((y) => (kind === "mic" ? { ...y, micOn: true } : { ...y, camOn: true }));
    return open(kind, kind === "mic" ? x.micId : x.camId);
  }, [close, open]);

  const choose = useCallback(async (kind: "mic" | "cam" | "speaker", id: string) => {
    localStorage.setItem(`riwaq.meet.${kind}`, id);
    setM((y) => ({ ...y, [`${kind}Id`]: id }));
    if (kind !== "speaker" && (kind === "mic" ? ref.current.micOn : ref.current.camOn)) return open(kind, id);
    return null;
  }, [open]);

  return { media: m, toggle, choose };
}

/** How loud the microphone is now, 0 to 1, read a few times a second. */
export function useLevel(track: MediaStreamTrack | null) {
  const [level, setLevel] = useState(0);
  useEffect(() => {
    if (!track) return setLevel(0);
    const ctx = new AudioContext();
    const src = ctx.createMediaStreamSource(new MediaStream([track]));
    const an = ctx.createAnalyser();
    an.fftSize = 512;
    src.connect(an);
    const buf = new Float32Array(an.fftSize);
    const timer = setInterval(() => {
      an.getFloatTimeDomainData(buf);
      let sum = 0;
      for (const v of buf) sum += v * v;
      // RMS on a rough loudness scale: speech sits around the middle.
      setLevel(Math.min(1, Math.sqrt(sum / buf.length) * 6));
    }, 100);
    return () => { clearInterval(timer); src.disconnect(); void ctx.close(); };
  }, [track]);
  return level;
}
