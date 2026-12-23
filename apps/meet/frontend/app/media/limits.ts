// The organization's limits on what each page sends (Admin, Meet, Media), and how one person's upload is divided.

export interface Limits {
  cameraHeight: number;
  screenHeight: number;
  screenFps: number;
  simulcast: boolean;
  audioFirst: boolean;
  /** Everything one person sends, together. */
  maxUploadKbps: number;
}

export const DEFAULT_LIMITS: Limits = { cameraHeight: 720, screenHeight: 1080, screenFps: 15, simulcast: true, audioFirst: true, maxUploadKbps: 4000 };

/** What a person wants to receive: what their connection takes, small pictures, or sound only. */
export type Watch = "auto" | "standard" | "off";

const AUDIO = 64;

/** The most each video may use (kbit/s), for one's camera and shared screen, on each of so many connections. */
export function divide(maxKbps: number, screenOn: boolean, connections = 1): { camera: number; screen: number } {
  const rest = Math.max(150, maxKbps / Math.max(1, connections) - AUDIO);
  // What is shown is what the others need to read; the camera gets by with less.
  const screen = Math.round(rest * (screenOn ? 0.6 : 1));
  return { camera: Math.round(screenOn ? rest - screen : rest), screen };
}

/** The sizes a camera is sent in to a media server, smallest first, within a budget: fewer sizes when it is small. */
export function layers(cameraKbps: number, height: number, full: number, simulcast: boolean): { height: number; kbps: number }[] {
  const low = { height: 180, kbps: 200 }, mid = { height: 360, kbps: 900 };
  const top = (used: number) => ({ height, kbps: Math.min(full, cameraKbps - used) });
  if (!simulcast || height <= 180 || cameraKbps < 500) return [top(0)];
  if (height <= 360 || cameraKbps < low.kbps + mid.kbps + 700) return [low, top(low.kbps)];
  return [low, mid, top(low.kbps + mid.kbps)];
}
