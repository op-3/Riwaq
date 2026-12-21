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

  const open = useCallback(async (kind: "mic" | "cam", deviceId: string) => {
    const want = kind === "mic"
      ? { audio: { ...AUDIO, noiseSuppression: initial.noise, ...(deviceId ? { deviceId: { exact: deviceId } } : {}) } }
      : { video: { ...VIDEO, ...(deviceId ? { deviceId: { exact: deviceId } } : {}) } };
    setM((x) => ({ ...x, asking: true }));
    try {
      const s = await navigator.mediaDevices.getUserMedia(want);
      const track = kind === "mic" ? s.getAudioTracks()[0]! : s.getVideoTracks()[0]!;
      setM((x) => {
        (kind === "mic" ? x.mic : x.cam)?.stop();
        return kind === "mic" ? { ...x, mic: track, micProblem: undefined, asking: false } : { ...x, cam: track, camProblem: undefined, asking: false };
      });
      void list(); // labels are readable once permission is given
      return track;
    } catch (e) {
      // A remembered device that is gone: try the default one.
      if (deviceId && e instanceof DOMException && e.name === "OverconstrainedError") return open(kind, "");
      setM((x) => (kind === "mic" ? { ...x, micOn: false, micProblem: problem(e), asking: false } : { ...x, camOn: false, camProblem: problem(e), asking: false }));
      return null;
    }
  }, [list, initial.noise]);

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
  useEffect(() => () => { ref.current.mic?.stop(); ref.current.cam?.stop(); }, []);

  const toggle = useCallback(async (kind: "mic" | "cam") => {
    const x = ref.current;
    const on = kind === "mic" ? x.micOn : x.camOn;
    if (on) {
      (kind === "mic" ? x.mic : x.cam)?.stop();
      setM((y) => (kind === "mic" ? { ...y, micOn: false, mic: null } : { ...y, camOn: false, cam: null }));
      return null;
    }
    setM((y) => (kind === "mic" ? { ...y, micOn: true } : { ...y, camOn: true }));
    return open(kind, kind === "mic" ? x.micId : x.camId);
  }, [open]);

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
