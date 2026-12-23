// Panels about how the meeting is shown and how it travels: the layout, the connection's own measurements, and the
// keyboard shortcuts. Nothing here is estimated: what this page can't measure isn't listed.

import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, ChoiceCard, DataList, Dialog, Icon, Segmented, useToast, type IconName } from "@riwaq/ui";
import type { EngineState } from "../media/engine";
import type { Watch } from "../media/limits";
import type { LegStats } from "../media/stats";
import { TILES, type Layout } from "../lib/layout";

export function LayoutDialog({ layout, perPage, onLayout, onPerPage, onClose }: { layout: Layout; perPage: number; onLayout: (l: Layout) => void; onPerPage: (n: number) => void; onClose: () => void }) {
  const { t } = useI18n();
  return (
    <Dialog width={440} title={t("layout.title")} onClose={onClose}>
      <div role="radiogroup" aria-label={t("layout.title")} className="flex flex-col gap-8">
        {(["auto", "grid", "speaker"] as const).map((l) => <ChoiceCard key={l} name="layout" checked={layout === l} onChange={() => onLayout(l)} title={t(`layout.${l}`)} hint={t(`layout.${l}Hint`)} />)}
      </div>
      <div className="flex flex-col items-start gap-8 pb-24">
        <h3 className="text-small font-medium">{t("layout.tiles")}</h3>
        <Segmented label={t("layout.tiles")} value={String(perPage)} options={TILES.map((n) => ({ value: String(n), label: String(n) }))} onChange={(v) => onPerPage(Number(v))} />
        <p className="text-caption text-muted">{t("layout.tilesHint")}</p>
      </div>
    </Dialog>
  );
}

type Level = "good" | "fair" | "poor" | "lost";
const BARS: Record<Level, { icon: IconName; tone: string }> = {
  good: { icon: "signal", tone: "text-ok" }, fair: { icon: "signal-high", tone: "text-warn" }, poor: { icon: "signal-low", tone: "text-bad" }, lost: { icon: "wifi-off", tone: "text-bad" },
};

/** One's own connections taken together: the worst delay and loss, all of the traffic, the largest pictures. */
export function total(legs: LegStats[]) {
  const on = legs.filter((l) => l.connected);
  const max = (f: (l: LegStats) => number) => on.reduce((a, l) => Math.max(a, f(l)), 0);
  const sum = (f: (l: LegStats) => number) => on.reduce((a, l) => a + f(l), 0);
  const sent = on.reduce<LegStats | null>((a, l) => (l.sentHeight > (a?.sentHeight ?? 0) ? l : a), null);
  const got = on.reduce<LegStats | null>((a, l) => (l.recvHeight > (a?.recvHeight ?? 0) ? l : a), null);
  return { connected: on.length > 0, relayed: on.some((l) => l.relayed), rtt: max((l) => l.rttMs), loss: max((l) => l.lossPct), up: sum((l) => l.sendKbps), down: sum((l) => l.recvKbps), sent, got };
}

export function ConnectionPanel({ s, onWatch }: { s: EngineState; onWatch: (w: Watch) => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const [tab, setTab] = useState<"you" | "people">("you");
  const legs = s.measured?.legs ?? {};
  const m = total(Object.values(legs));
  const mode = s.mode?.mode;
  const rate = (k: number) => (k >= 1000 ? t("conn.mbps", { value: (k / 1000).toFixed(1) }) : t("conn.kbps", { value: Math.round(k) }));
  const size = (w: number, h: number, fps: number) => <span dir="ltr">{`${w}×${h} · ${t("conn.fps", { value: Math.round(fps) })}`}</span>;
  const type = !mode ? t("room.mode_none") : t(`conn.via_${mode}`) + (m.relayed ? ` · ${t("conn.relayed")}` : "");
  const own = BARS[s.quality.level as Level] ?? BARS.good;
  const rows: [string, React.ReactNode][] = [
    [t("conn.type"), type],
    ...(m.connected ? [
      [t("conn.rtt"), t("conn.ms", { value: Math.round(m.rtt) })], [t("conn.loss"), `${m.loss.toFixed(1)}%`],
      [t("conn.up"), rate(m.up)], [t("conn.down"), rate(m.down)],
      ...(m.sent ? [[t("conn.sending"), size(m.sent.sentWidth, m.sent.sentHeight, m.sent.sentFps)]] : []),
      ...(m.got ? [[t("conn.receiving"), size(m.got.recvWidth, m.got.recvHeight, m.got.recvFps)]] : []),
    ] as [string, React.ReactNode][] : []),
  ];
  const copy = async () => {
    const text = [`${t("conn.title")} · ${new Date().toISOString()}`, `${s.quality.level}${s.quality.cause ? ` (${s.quality.cause})` : ""} · ${mode ?? "none"} · ${s.mode?.reason ?? ""}`,
      ...Object.entries(legs).map(([, l], i) => `#${i + 1} ${l.candidate || "-"}${l.relayed ? " relayed" : ""} rtt ${Math.round(l.rttMs)} ms, loss ${l.lossPct.toFixed(1)}%, up ${Math.round(l.sendKbps)} kbps, down ${Math.round(l.recvKbps)} kbps, sent ${l.sentWidth}x${l.sentHeight}@${Math.round(l.sentFps)}, received ${l.recvWidth}x${l.recvHeight}@${Math.round(l.recvFps)}, limited ${l.limited}`),
      navigator.userAgent].join("\n");
    try { await navigator.clipboard.writeText(text); toast({ tone: "ok", text: t("conn.copied") }); } catch { toast({ tone: "bad", text: t("conn.notCopied") }); }
  };
  return (
    <div className="flex flex-col gap-16">
      <Segmented label={t("conn.title")} value={tab} options={[{ value: "you", label: t("room.you") }, { value: "people", label: t("room.people") }]} onChange={setTab} />
      {tab === "you" ? <>
        <p className="flex items-center gap-12 text-small"><Icon name={own.icon} className={own.tone} />
          <span><span className="block font-medium">{t(`conn.level_${s.quality.level}`)}</span>{s.quality.cause && <span className="text-muted">{t(`conn.cause_${s.quality.cause}`)}</span>}</span></p>
        <DataList rows={rows} />
        {!m.connected && <p className="text-small text-muted">{t("conn.nothingYet")}</p>}
        <div className="flex flex-col items-start gap-8">
          <h3 className="text-small font-medium">{t("conn.quality")}</h3>
          <Segmented label={t("conn.quality")} value={s.watch} options={(["auto", "standard", "off"] as const).map((w) => ({ value: w, label: t(`conn.watch_${w}`) }))} onChange={onWatch} />
          <p className="text-caption text-muted">{t(`conn.watch_${s.watch}Hint`)}</p>
        </div>
        <Button kind="secondary" icon="copy" className="self-start" onClick={() => void copy()}>{t("conn.copy")}</Button>
      </> : <>
        {s.peers.length === 0 && <p className="text-small text-muted">{t("conn.nobody")}</p>}
        <ul className="flex flex-col">
          {s.peers.map((p) => {
            const level: Level = p.away ? "lost" : p.quality ?? "good", leg = legs[p.id];
            return (
              <li key={p.id} className="flex items-center gap-10 border-b border-line py-10">
                <Avatar name={p.name} size={32} />
                <span className="min-w-0 flex-1 text-small"><bdi className="block truncate font-medium">{p.name}</bdi>
                  <span className="text-muted">{[p.away ? t("room.away") : p.quality ? t(`conn.level_${level}`) : t("conn.notReported"), p.cause && t(`conn.cause_${p.cause}`), leg?.connected && t(leg.relayed ? "conn.relayed" : "conn.direct")].filter(Boolean).join(" · ")}</span></span>
                {(p.quality || p.away) && <Icon name={BARS[level].icon} size={18} className={BARS[level].tone} />}
              </li>
            );
          })}
        </ul>
        <p className="flex gap-10 rounded-md bg-lav-soft p-14 text-small"><Icon name="info" size={18} className="shrink-0 text-violet" />{t(mode === "host" ? "conn.noteHost" : "conn.note")}</p>
      </>}
    </div>
  );
}

export const SHORTCUTS = [["mic", "Ctrl + D"], ["cam", "Ctrl + E"], ["hand", "Ctrl + Alt + H"], ["chat", "Ctrl + Alt + C"], ["people", "Ctrl + Alt + P"], ["captions", "Ctrl + Alt + K"], ["list", "Shift + ?"]] as const;

/** Which shortcut a key press is. By the key's place on the board, so that they work with an Arabic layout too. */
export function shortcut(e: Pick<KeyboardEvent, "ctrlKey" | "altKey" | "shiftKey" | "metaKey" | "code" | "key">): (typeof SHORTCUTS)[number][0] | null {
  if (e.metaKey) return null;
  if (e.ctrlKey && !e.shiftKey) {
    if (!e.altKey) return e.code === "KeyD" ? "mic" : e.code === "KeyE" ? "cam" : null;
    return ({ KeyH: "hand", KeyC: "chat", KeyP: "people", KeyK: "captions" } as const)[e.code as "KeyH"] ?? null;
  }
  return !e.ctrlKey && !e.altKey && (e.key === "?" || e.key === "؟") ? "list" : null;
}

export function ShortcutsDialog({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  return (
    <Dialog width={480} icon="keyboard" tone="lav" title={t("keys.title")} description={t("keys.hint")} onClose={onClose} footer={<Button onClick={onClose}>{t("ui.close")}</Button>}>
      <DataList rows={SHORTCUTS.map(([k, keys]) => [t(`keys.${k}`), <kbd key={k} dir="ltr" className="rounded-xs bg-canvas px-8 py-4 font-sans text-caption">{keys}</kbd>])} />
    </Dialog>
  );
}
