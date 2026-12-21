// The media harness page: one participant, run by tests/media/run.mjs in a browser with fake devices. It uses
// Meet's real media engine (apps/meet/frontend/app/media) against mediabench, and records once a second what the
// engine measures plus what this page sees: frames received per person, and their glass-to-glass delay, from a
// send time drawn into every frame.
import { Engine, type EngineState } from "../../../apps/meet/frontend/app/media/engine";

const q = new URLSearchParams(location.search);
const room = q.get("room") ?? "bench";
const name = q.get("name") ?? "p";
const W = +(q.get("w") ?? 1280), H = +(q.get("h") ?? 720), FPS = +(q.get("fps") ?? 30);
const roomParams = ["mode", "allowed", "directMax", "hostMax", "streamKbps", "minCores", "minUplink", "grace"]
  .filter((k) => q.has(k)).map((k) => `&${k}=${encodeURIComponent(q.get(k)!)}`).join("");

// The send time, in 32 blocks along the top of the picture: white for 1, black for 0.
const BITS = 32;
function stamped(cam: MediaStreamTrack): MediaStreamTrack {
  const video = document.createElement("video");
  video.muted = true;
  video.srcObject = new MediaStream([cam]);
  void video.play();
  const c = document.createElement("canvas");
  c.width = W;
  c.height = H;
  const g = c.getContext("2d")!;
  const bw = Math.floor((W * 0.6) / BITS), bh = Math.max(8, Math.floor(H / 20));
  const draw = () => {
    g.drawImage(video, 0, 0, W, H);
    const t = Date.now() >>> 0;
    for (let i = 0; i < BITS; i++) {
      g.fillStyle = (t >>> (BITS - 1 - i)) & 1 ? "#fff" : "#000";
      g.fillRect(i * bw, 0, bw, bh);
    }
  };
  setInterval(draw, 1000 / FPS);
  return c.captureStream(FPS).getVideoTracks()[0]!;
}

// A shared screen: a 1920x1080 page of text that changes every 2 s, 5 frames a second, stamped like the camera.
function screen(): MediaStreamTrack {
  const c = document.createElement("canvas");
  c.width = 1920;
  c.height = 1080;
  const g = c.getContext("2d")!;
  const bw = Math.floor((1920 * 0.6) / BITS), bh = 54;
  const draw = () => {
    const page = Math.floor(Date.now() / 2000);
    g.fillStyle = "#fff";
    g.fillRect(0, 0, 1920, 1080);
    g.fillStyle = "#222";
    g.font = "28px sans-serif";
    for (let line = 0; line < 30; line++)
      g.fillText(`Page ${page} line ${line}: the quick brown fox jumps over the lazy dog ${(page * 31 + line * 7) % 997}`, 80, 120 + line * 32);
    const t = Date.now() >>> 0;
    for (let i = 0; i < BITS; i++) {
      g.fillStyle = (t >>> (BITS - 1 - i)) & 1 ? "#fff" : "#000";
      g.fillRect(i * bw, 0, bw, bh);
    }
  };
  setInterval(draw, 200);
  return c.captureStream(5).getVideoTracks()[0]!;
}

// Reads the send time back from a received frame.
const probe = document.createElement("canvas");
const pg = probe.getContext("2d", { willReadFrequently: true })!;
function readStamp(v: HTMLVideoElement): number | undefined {
  const w = v.videoWidth, h = v.videoHeight;
  if (!w || !h || h < 300) return undefined; // too small to read reliably (a low simulcast layer)
  probe.width = w;
  probe.height = Math.max(8, Math.floor(h / 20));
  pg.drawImage(v, 0, 0, w, h, 0, 0, w, h);
  const bw = (w * 0.6) / BITS, y = Math.floor(probe.height / 2);
  const row = pg.getImageData(0, y, Math.floor(bw * BITS), 1).data;
  let t = 0;
  for (let i = 0; i < BITS; i++) {
    const x = Math.floor(i * bw + bw / 2);
    t = ((t << 1) | (row[x * 4]! > 128 ? 1 : 0)) >>> 0;
  }
  const now = Date.now() >>> 0;
  const d = (now - t) >>> 0;
  return d < 10_000 ? d : undefined; // a misread is not a measurement
}

interface Seen { frames: number; delays: number[]; height: number; }
const seen = new Map<string, Seen>();
const videos = new Map<string, HTMLVideoElement>();
let state: EngineState | undefined;
const samples: unknown[] = [];

// The encodings each video sender really uses (direct and host modes), to check what the engine set.
function senders(): unknown[] {
  const t = (engineRef as unknown as { transport?: { legs?: Map<string, { pc: RTCPeerConnection }> } })?.transport;
  const out: unknown[] = [];
  for (const leg of t?.legs?.values() ?? []) {
    for (const s of leg.pc.getSenders()) {
      if (s.track?.kind !== "video") continue;
      const p = s.getParameters() as RTCRtpSendParameters & { degradationPreference?: string };
      out.push({ maxBitrate: p.encodings?.[0]?.maxBitrate, degradation: p.degradationPreference, height: s.track.getSettings().height });
    }
  }
  return out;
}
let engineRef: Engine | undefined;

function show(id: string, track: MediaStreamTrack | undefined) {
  let v = videos.get(id);
  if (!track) {
    v?.remove();
    videos.delete(id);
    return;
  }
  if (!v) {
    v = document.createElement("video");
    v.muted = true;
    v.autoplay = true;
    v.playsInline = true;
    v.width = 320;
    document.body.append(v);
    videos.set(id, v);
    const s: Seen = { frames: 0, delays: [], height: 0 };
    seen.set(id, s);
    const onFrame = () => {
      s.frames++;
      s.height = v!.videoHeight;
      if (s.frames % 5 === 0) {
        const d = readStamp(v!);
        if (d !== undefined) s.delays.push(d);
      }
      if (videos.get(id) === v) v!.requestVideoFrameCallback(onFrame);
    };
    v.requestVideoFrameCallback(onFrame);
  }
  if ((v.srcObject as MediaStream | null)?.getVideoTracks()[0] !== track) v.srcObject = new MediaStream([track]);
}

async function main() {
  const media = await navigator.mediaDevices.getUserMedia({ audio: true, video: { width: W, height: H, frameRate: FPS } });
  const cam = q.get("stamp") === "0" ? media.getVideoTracks()[0]! : stamped(media.getVideoTracks()[0]!);
  const engine = new Engine({
    ticket: async () => ((await (await fetch(`/ticket?room=${room}&name=${name}${roomParams}`)).json()) as { url: string }).url,
    onChange: (s) => {
      state = s;
      for (const p of s.peers) {
        show(p.id, s.tracks[p.id]?.cam);
        engine.want(p.id, "cam", { width: 640, height: 360 });
        show(`${p.id}/screen`, s.tracks[p.id]?.screen);
        if (s.tracks[p.id]?.screen) engine.want(p.id, "screen", { width: 1920, height: 1080 });
      }
      for (const id of videos.keys()) if (!s.peers.some((p) => p.id === id.split("/")[0])) show(id, undefined);
    },
    probeUrl: q.get("probe") === "0" ? undefined : "/probe",
    statsEvery: 1000,
  });
  engineRef = engine;
  await engine.setLocal("mic", media.getAudioTracks()[0]!);
  await engine.setLocal("cam", cam);
  if (q.get("screen") === "1") await engine.setLocal("screen", screen());
  engine.start();
  (window as unknown as { bench: object }).bench = {
    engine,
    // Called by the harness once a second: everything since the last call.
    take() {
      const s = state;
      const per: Record<string, { frames: number; height: number; delayP50?: number; delayP95?: number }> = {};
      for (const [id, x] of seen) {
        const d = [...x.delays].sort((a, b) => a - b);
        per[id] = { frames: x.frames, height: x.height, delayP50: d[Math.floor(d.length / 2)], delayP95: d[Math.floor(d.length * 0.95)] };
        x.frames = 0;
        x.delays = [];
      }
      const sample = { t: Date.now(), status: s?.status, reason: s?.reason, mode: s?.mode?.mode, epoch: s?.mode?.epoch, modeReason: s?.mode?.reason,
        host: s?.mode?.host, self: s?.self?.id, peers: s?.peers.map((p) => ({ id: p.id, name: p.name, quality: p.quality, cause: p.cause })),
        quality: s?.quality, lastSwitchMs: s?.lastSwitchMs, legs: s?.measured?.legs, seen: per, senders: senders() };
      samples.push(sample);
      return sample;
    },
    leave: () => engine.leave(),
  };
}

void main().catch((e: unknown) => {
  (window as unknown as { benchError: string }).benchError = String(e);
});
