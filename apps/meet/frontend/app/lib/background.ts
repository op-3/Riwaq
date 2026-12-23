// What is behind the person in their own picture: blurred, or replaced with a drawing. It is done on this device: the
// camera's picture goes to a small model (MediaPipe Selfie Segmentation, Apache 2.0, served by this installation)
// that tells the person from the rest, and only the finished picture is sent.

import modelLandscape from "@mediapipe/selfie_segmentation/selfie_segmentation_landscape.tflite?url";
import graph from "@mediapipe/selfie_segmentation/selfie_segmentation.binarypb?url&no-inline";
import loader from "@mediapipe/selfie_segmentation/selfie_segmentation.js?url";
import wasmJs from "@mediapipe/selfie_segmentation/selfie_segmentation_solution_simd_wasm_bin.js?url";
import wasm from "@mediapipe/selfie_segmentation/selfie_segmentation_solution_simd_wasm_bin.wasm?url";
import arcade from "../backgrounds/arcade.svg?url";
import evening from "../backgrounds/evening.svg?url";
import garden from "../backgrounds/garden.svg?url";
import sand from "../backgrounds/sand.svg?url";

export const IMAGES = { arcade, evening, sand, garden } as const;
export type Backdrop = "" | "light" | "blur" | keyof typeof IMAGES;
export const isBackdrop = (s: string): s is Backdrop => s === "" || s === "light" || s === "blur" || s in IMAGES;

type Results = { segmentationMask: CanvasImageSource; image: CanvasImageSource };
interface Segmenter {
  setOptions(o: { modelSelection: 0 | 1; selfieMode: boolean }): void;
  onResults(f: (r: Results) => void): void;
  initialize(): Promise<void>;
  send(i: { image: HTMLVideoElement }): Promise<void>;
}

const files: Record<string, string> = {
  "selfie_segmentation_landscape.tflite": modelLandscape,
  "selfie_segmentation.binarypb": graph,
  "selfie_segmentation_solution_simd_wasm_bin.js": wasmJs,
  "selfie_segmentation_solution_simd_wasm_bin.wasm": wasm,
};

// Loaded when first used (6 MB), and kept: starting it takes seconds.
let loading: Promise<Segmenter> | undefined;
const segmenter = () => (loading ??= (async () => {
  await new Promise<void>((ok, bad) => {
    const s = document.createElement("script");
    s.src = loader;
    s.onload = () => ok();
    s.onerror = () => bad(new Error("not loaded"));
    document.head.append(s);
  });
  const S = (window as unknown as { SelfieSegmentation: new (o: { locateFile: (f: string) => string }) => Segmenter }).SelfieSegmentation;
  const s = new S({ locateFile: (f) => files[f] ?? f });
  s.setOptions({ modelSelection: 1, selfieMode: false });
  await s.initialize();
  return s;
})().catch((e: unknown) => { loading = undefined; throw e; }));

const picture = (url: string) => new Promise<HTMLImageElement>((ok, bad) => {
  const i = new Image();
  i.onload = () => ok(i);
  i.onerror = () => bad(new Error("no picture"));
  i.src = url;
});

export interface Behind { track: MediaStreamTrack; set(b: Backdrop): Promise<void>; stop(): void }

/** The camera's track with something else behind the person. It rejects when this browser can't do it; the camera's own picture is then not sent in its place. */
export async function behind(raw: MediaStreamTrack, first: Backdrop): Promise<Behind> {
  const video = document.createElement("video");
  video.muted = video.playsInline = true;
  video.srcObject = new MediaStream([raw]);
  const [s] = await Promise.all([segmenter(), video.play()]);

  const canvas = document.createElement("canvas"), small = document.createElement("canvas");
  const g = canvas.getContext("2d")!, sg = small.getContext("2d")!;
  let what = first, img: HTMLImageElement | null = null;
  const set = async (b: Backdrop) => {
    img = b in IMAGES ? await picture(IMAGES[b as keyof typeof IMAGES]) : null;
    what = b;
  };
  await set(first);

  const draw = (r: Results) => {
    const w = video.videoWidth, h = video.videoHeight;
    if (!w || !h) return;
    if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; }
    g.globalCompositeOperation = "copy";
    g.drawImage(r.segmentationMask, 0, 0, w, h);
    g.globalCompositeOperation = "source-in";
    g.drawImage(r.image, 0, 0, w, h);
    g.globalCompositeOperation = "destination-over";
    if (img) {
      const k = Math.max(w / img.naturalWidth, h / img.naturalHeight), iw = img.naturalWidth * k, ih = img.naturalHeight * k;
      g.drawImage(img, (w - iw) / 2, (h - ih) / 2, iw, ih);
      return;
    }
    // Blurred small and enlarged: the same look for far less work. Without canvas filters (Safari), only smaller.
    const by = "filter" in sg ? 4 : what === "blur" ? 24 : 12;
    small.width = Math.max(1, Math.round(w / by));
    small.height = Math.max(1, Math.round(h / by));
    if ("filter" in sg) sg.filter = `blur(${what === "blur" ? 6 : 2.5}px)`;
    sg.drawImage(r.image, 0, 0, small.width, small.height);
    g.drawImage(small, 0, 0, w, h);
  };

  s.onResults(draw);
  await s.send({ image: video }); // the first picture is ready before anything is sent
  const track = canvas.captureStream(30).getVideoTracks()[0]!;
  let busy = false, failed = 0;
  const clock = new Worker(new URL("./tick.worker.ts", import.meta.url), { type: "module" });
  clock.onmessage = () => {
    if (busy || video.readyState < 2) return; // a slow device skips pictures rather than falling behind
    busy = true;
    s.send({ image: video }).then(() => { failed = 0; }, () => {
      // It stopped working: the picture ends, and the page shows the camera as off.
      if (++failed === 10) { stop(); raw.dispatchEvent(new Event("ended")); }
    }).finally(() => { busy = false; });
  };
  clock.postMessage(1000 / 30);
  const stop = () => {
    clock.terminate();
    track.stop();
    video.srcObject = null;
  };
  return { track, set, stop };
}
