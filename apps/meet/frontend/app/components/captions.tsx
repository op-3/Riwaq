// Live captions in the meeting: each person chooses to see them; while anyone does, everyone is told, and each
// page whose microphone is on sends its own speech to the organization's server, which turns it into text for the
// people who see captions. Nothing is kept. The language is the one people speak (recognition), not a translation.
// The room decides who may turn captions on (see the server's live/captions.go); these only show it.

import { useCallback, useEffect, useRef, useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Field, Icon, Segmented, Select, cx } from "@riwaq/ui";

/** Captions in the room, as this page sees them. */
export type CaptionsState = { offered: boolean; on: boolean; mine: boolean; lang: string; langs: string[] };
export const noCaptions: CaptionsState = { offered: false, on: false, mine: false, lang: "", langs: [] };

type Line = { from: string; seq: number; text: string; final: boolean; at: number };

export type CaptionLook = { size: "default" | "large" | "larger"; position: "bottom" | "top" };
const LOOK_KEY = "riwaq.meet.captions";
const SIZES = ["default", "large", "larger"] as const;

/** How captions look: each person's own choice, kept in this browser. */
export function useCaptionLook(): [CaptionLook, (l: CaptionLook) => void] {
  const [look, setLook] = useState<CaptionLook>(() => {
    try {
      const v = JSON.parse(localStorage.getItem(LOOK_KEY) ?? "{}") as Partial<CaptionLook>;
      return { size: SIZES.includes(v.size as CaptionLook["size"]) ? v.size! : "default", position: v.position === "top" ? "top" : "bottom" };
    } catch {
      return { size: "default", position: "bottom" };
    }
  });
  const save = useCallback((l: CaptionLook) => {
    setLook(l);
    try { localStorage.setItem(LOOK_KEY, JSON.stringify(l)); } catch { /* private browsing: for this visit only */ }
  }, []);
  return [look, save];
}

// What was said stays on screen this long after it is final.
const KEEP = 6000;

/** The latest text from each utterance, in memory only, for a few seconds. */
export function useCaptionLines() {
  const [lines, setLines] = useState<Line[]>([]);
  const add = useCallback((l: Omit<Line, "at">) => {
    setLines((ls) => {
      const now = Date.now();
      const rest = ls.filter((x) => !(x.from === l.from && x.seq === l.seq) && (!x.final || now - x.at < KEEP));
      if (!l.text) return rest; // a final with nothing recognized takes its interim away
      return [...rest, { ...l, at: now }].slice(-8);
    });
  }, []);
  const clear = useCallback(() => setLines([]), []);
  useEffect(() => {
    if (lines.length === 0) return;
    const i = setTimeout(() => setLines((ls) => ls.filter((x) => !x.final || Date.now() - x.at < KEEP)), 1000);
    return () => clearTimeout(i);
  }, [lines]);
  return { lines, add, clear };
}

/** What the bar shows: the latest speaker and what they said lately, oldest first. */
export function latest(lines: Line[]): { from: string; text: string } | null {
  const last = lines[lines.length - 1];
  if (!last) return null;
  const said: string[] = [];
  for (let i = lines.length - 1; i >= 0 && lines[i]!.from === last.from; i--) said.unshift(lines[i]!.text);
  return { from: last.from, text: said.join(" ") };
}

/**
 * Sends one's own microphone to the meeting while `active`: 16 kHz audio in 100 ms pieces. Stops, and closes the
 * audio graph, as soon as captions are off or the microphone is.
 */
export function useSpeech(active: boolean, mic: MediaStreamTrack | null, send: (b: ArrayBuffer) => void, onFail: () => void) {
  const out = useRef({ send, onFail });
  out.current = { send, onFail };
  useEffect(() => {
    if (!active || !mic || mic.readyState !== "live") return;
    const ctx = new AudioContext();
    let stopped = false;
    void (async () => {
      try {
        await ctx.audioWorklet.addModule(`${import.meta.env.BASE_URL}speech-worklet.js`);
        if (stopped) return;
        const src = ctx.createMediaStreamSource(new MediaStream([mic]));
        const node = new AudioWorkletNode(ctx, "riwaq-speech");
        node.port.onmessage = (e: MessageEvent<ArrayBuffer>) => out.current.send(e.data);
        const mute = ctx.createGain(); // pulls the graph without playing one's own voice back
        mute.gain.value = 0;
        src.connect(node).connect(mute).connect(ctx.destination);
        if (ctx.state === "suspended") await ctx.resume();
      } catch {
        if (!stopped) out.current.onFail();
      }
    })();
    return () => {
      stopped = true;
      void ctx.close();
    };
  }, [active, mic]);
}

// Text sizes from the design: 17/26 by default, 22/32 large; larger is one step more.
const TEXT = { default: "text-[17px] leading-[26px]", large: "text-[22px] leading-[32px]", larger: "text-[28px] leading-[40px]" } as const;
const TWO_LINES = { default: "max-h-[52px]", large: "max-h-[64px]", larger: "max-h-[80px]" } as const;

/**
 * The caption bar: who is speaking and what they said, two lines at most with the newest at the bottom. When
 * captions can't be made, it says why instead. The whole bar runs in the direction of what is said (a <bdi>, the name,
 * doesn't count for dir="auto"), whatever the interface's language.
 */
export function CaptionBar({ lines, look, nameOf, problem }: { lines: Line[]; look: CaptionLook; nameOf: (id: string) => string; problem?: string | null }) {
  const { t } = useI18n();
  const now = latest(lines);
  if (problem) return <p role="status" className="py-8 text-center text-small">{t(`cap.problem_${problem}`)}</p>;
  if (!now) return null;
  return (
    <div aria-live="polite" dir="auto" className="w-full max-w-720 rounded-lg bg-ink/82 px-18 py-12">
      <p className="text-caption text-on-dark-muted"><bdi>{nameOf(now.from) || t("cap.someone")}</bdi></p>
      <div className={cx("flex flex-col justify-end overflow-hidden", TWO_LINES[look.size])}>
        <p className={TEXT[look.size]}>{now.text}</p>
      </div>
    </div>
  );
}

/** Captions' settings, above the toolbar: the language people speak (hosts choose it), position and text size. */
export function CaptionSettings({ caps, look, runs, onLook, onLang, onClose }: {
  caps: CaptionsState; look: CaptionLook; runs: boolean; onLook: (l: CaptionLook) => void; onLang: (l: string) => void; onClose: () => void;
}) {
  const { t } = useI18n();
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => box.current?.focus(), []);
  return (
    <div ref={box} role="dialog" aria-label={t("cap.title")} tabIndex={-1} onKeyDown={(e) => { if (e.key === "Escape") onClose(); }} className="flex w-340 flex-col gap-16 rounded-lg bg-surface p-16 text-text shadow-popover">
      <div className="flex items-center justify-between">
        <h2 className="text-card">{t("cap.title")}</h2>
        <button type="button" onClick={onClose} aria-label={t("ui.close")} className="flex size-32 items-center justify-center rounded-pill hover:bg-canvas"><Icon name="x" size={16} /></button>
      </div>
      <Field label={t("cap.spoken")} hint={runs ? undefined : t("cap.spokenByHost")}>
        <Select value={caps.lang} disabled={!runs || caps.langs.length < 2} onChange={(e) => onLang(e.target.value)}
          options={caps.langs.map((l) => ({ value: l, label: t(`cap.lang_${l}`) }))} />
      </Field>
      <div className="flex flex-col gap-6">
        <span className="text-small text-muted">{t("cap.position")}</span>
        <Segmented label={t("cap.position")} value={look.position} onChange={(position) => onLook({ ...look, position })}
          options={[{ value: "bottom", label: t("cap.bottom") }, { value: "top", label: t("cap.top") }]} />
      </div>
      <div className="flex flex-col gap-6">
        <span className="text-small text-muted">{t("cap.size")}</span>
        <Segmented label={t("cap.size")} value={look.size} onChange={(size) => onLook({ ...look, size })}
          options={SIZES.map((s) => ({ value: s, label: t(`cap.size_${s}`) }))} />
      </div>
      <p className="text-caption text-muted">{t("cap.private")}</p>
    </div>
  );
}

/** In the top bar while anyone sees captions: everyone's speech is then sent to the server to be recognized. */
export function CaptionsChip() {
  const { t } = useI18n();
  return <span className="flex items-center gap-6"><Icon name="captions" size={16} />{t("cap.on")}</span>;
}

/** When captions can't keep up, over the caption bar. */
export function CaptionsWarning({ reason }: { reason: string }) {
  const { t } = useI18n();
  return (
    <span role="status" className="flex items-center gap-6 rounded-pill bg-warn-bg px-12 py-4 text-small text-warn">
      <Icon name="triangle-alert" size={16} />{t(`cap.problem_${reason}`)}
    </span>
  );
}
