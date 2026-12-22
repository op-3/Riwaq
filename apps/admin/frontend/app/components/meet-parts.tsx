import notAnswering from "@riwaq/assets/illustrations/service-alert.svg";
import appsArt from "@riwaq/assets/illustrations/apps.svg";
import { type ReactNode } from "react";
import { NavLink } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Badge, Button, ButtonLink, cx, Icon, PageTitle, Select, StateMessage, Tabs, type Tone } from "@riwaq/ui";
import { api, type Action, type Department, type GroupRow } from "../lib/api";
import { useCan, useMe } from "../lib/me";
import { shares, type Mode, type Problem, type Quality, type Server } from "../lib/meet";
import { Header } from "./header";

/** The title and the sections of Meet's pages. A page inside a section names the page above it. */
export function MeetTop({ title, parent, actions, badge }: { title: ReactNode; parent?: { to: string; label: string }; actions?: ReactNode; badge?: ReactNode }) {
  const { t } = useI18n();
  return (
    <>
      <Header><PageTitle title={title} parent={parent ?? { to: "/meet", label: t("meet.title") }} badge={badge} /></Header>
      <Tabs label={t("meet.title")} actions={actions} items={[
        { to: "/meet", label: t("meet.tabs.overview"), end: true },
        { to: "/meet/policies", label: t("meet.tabs.policies") },
        { to: "/meet/media", label: t("meet.tabs.media") },
        { to: "/meet/servers", label: t("meet.tabs.servers") },
        { to: "/meet/live", label: t("meet.tabs.live") },
        { to: "/meet/recordings", label: t("meet.tabs.recordings") },
        { to: "/meet/captions", label: t("meet.tabs.captions") },
        { to: "/meet/reports", label: t("meet.tabs.reports") },
      ]} />
    </>
  );
}

export function MeetProblem({ problem }: { problem: Problem }) {
  const { t } = useI18n();
  const can = useCan();
  if (problem === "meet_absent") {
    return (
      <div className="rounded-lg bg-surface">
        <StateMessage art={appsArt} title={t("meet.absent")} actions={can("apps", "view") && <ButtonLink to="/apps/center" icon="app-window">{t("meet.openCenter")}</ButtonLink>}>{t("meet.absentHint")}</StateMessage>
      </div>
    );
  }
  return (
    <div className="rounded-lg bg-surface">
      <StateMessage art={notAnswering} title={t("meet.unreachable")} actions={can("monitoring", "view") && <ButtonLink kind="secondary" to="/monitoring">{t("meet.openMonitoring")}</ButtonLink>}>{t("meet.unreachableHint")}</StateMessage>
    </div>
  );
}

/** Whether this person may do something to Meet everywhere: Meet has no part of its own per department. */
export function useMayMeet() {
  const me = useMe();
  return (action: Action) => me.permissions.meet?.[action] === "all";
}

/** The list of pages inside a section, beside them, or above them on a phone. */
export function SideMenu({ label, items, children }: { label: string; items: { to: string; label: string; end?: boolean }[]; children: ReactNode }) {
  return (
    <div className="grid items-start gap-20 lg:grid-cols-[220px_minmax(0,1fr)]">
      <nav aria-label={label} className="flex gap-4 overflow-x-auto [scrollbar-width:none] lg:flex-col">
        {items.map((i) => (
          <NavLink key={i.to} to={i.to} end={i.end} preventScrollReset className="shrink-0 rounded-md px-12 py-9 text-small text-muted transition-colors hover:text-text aria-[current=page]:bg-surface aria-[current=page]:font-medium aria-[current=page]:text-text">{i.label}</NavLink>
        ))}
      </nav>
      <div className="flex min-w-0 flex-col gap-16">{children}</div>
    </div>
  );
}

/** Stays in sight while something is changed and not saved. */
export function SaveBar({ show, busy, onSave, onReset }: { show: boolean; busy: boolean; onSave: () => void; onReset: () => void }) {
  const { t } = useI18n();
  if (!show) return null;
  return (
    <div role="region" aria-label={t("meet.unsaved")} className="sticky bottom-16 z-10 flex min-h-54 flex-wrap items-center gap-10 rounded-[27px] bg-ink py-8 ps-18 pe-8 text-small text-on-dark">
      <Icon name="info" size={16} /><span className="flex-1">{t("meet.unsaved")}</span>
      <button type="button" onClick={onReset} disabled={busy} className="rounded-pill px-14 py-8 hover:bg-ink-3">{t("meet.discard")}</button>
      <Button kind="accent" loading={busy} onClick={onSave}>{t("meet.saveChanges")}</Button>
    </div>
  );
}

const BARS: Record<Quality, [number, string]> = { good: [4, "bg-ok-dot"], fair: [3, "bg-warn-dot"], poor: [1, "bg-bad-dot"], lost: [0, ""] };

/** Four bars, with the quality in words for those who can't see them or their color. */
export function QualityBars({ quality }: { quality: Quality | null }) {
  const { t } = useI18n();
  if (!quality) return <span className="text-muted" title={t("meet.notMeasured")}><span aria-hidden>–</span><span className="sr-only">{t("meet.notMeasured")}</span></span>;
  const [on, tone] = BARS[quality], text = t(`meet.quality.${quality}`);
  return (
    <span role="img" aria-label={text} title={text} dir="ltr" className="inline-flex h-14 items-end gap-2">
      {[4, 7, 10, 14].map((h, i) => <span key={h} className={cx("w-3 rounded-[1px]", i < on ? tone : "bg-line-2")} style={{ height: h }} />)}
    </span>
  );
}

const PARTS = ["bg-violet", "bg-lav-deep", "bg-pink", "bg-warn-dot", "bg-bad-dot", "bg-line-2"];

/** Parts of a whole in one bar, with a legend that says the same in text. */
export function ShareBar({ label, parts }: { label: string; parts: { label: string; value: number }[] }) {
  const { t } = useI18n();
  const shown = parts.filter((p) => p.value > 0), pct = shares(shown.map((p) => p.value));
  if (shown.length === 0) return <p className="text-small text-muted">{t("meet.nothingYet")}</p>;
  return (
    <div>
      <div aria-hidden className="flex h-10 gap-1 overflow-hidden rounded-pill">{shown.map((p, i) => <span key={p.label} className={PARTS[i % PARTS.length]} style={{ flexGrow: p.value, flexBasis: 0 }} />)}</div>
      <ul aria-label={label} className="mt-12 flex flex-wrap gap-x-18 gap-y-6 text-small">
        {shown.map((p, i) => <li key={p.label} className="flex items-center gap-6"><span aria-hidden className={cx("size-8 rounded-pill", PARTS[i % PARTS.length])} />{p.label}<span className="font-medium">{t("meet.pct", { n: pct[i]! })}</span></li>)}
      </ul>
    </div>
  );
}

/** "45 min" or "1 h 10 min". */
export function useMinutes() {
  const { t } = useI18n();
  return (n: number) => (n < 60 ? t("meet.min", { m: n }) : n % 60 === 0 ? t("meet.hours", { count: n / 60 }) : t("meet.hourMin", { h: Math.floor(n / 60), m: n % 60 }));
}

export const since = (at: string, now = Date.now()) => Math.max(0, Math.round((now - Date.parse(at)) / 60_000));

export function useSpeed() {
  const { t } = useI18n();
  return (bps: number) => { const m = (bps * 8) / 1e6; return t("meet.mbps", { n: m >= 10 ? Math.round(m) : Math.round(m * 10) / 10 }); };
}

export function useModeName() {
  const { t } = useI18n();
  return (m: Mode | "none" | "auto" | "" | string) => t(`meet.modes.${m || "none"}`);
}

/** Beside the title of a meeting whose server can't see or hear it. */
export function Encrypted() {
  const { t } = useI18n();
  return <span title={t("meet.e2ee")} className="shrink-0 text-violet"><Icon name="lock-keyhole" size={14} /><span className="sr-only">{t("meet.e2ee")}</span></span>;
}

/** How a server is, in one word: what an administrator set it to, or else whether it answers and has room. */
export function serverState(s: Server): { key: string; tone: Tone } {
  if (s.state !== "active") return { key: s.state, tone: "neutral" };
  if (!s.health || s.health.checked.startsWith("0001")) return { key: "unknown", tone: "neutral" };
  if (!s.health.up) return { key: "down", tone: "bad" };
  if (s.maxPeople > 0 && s.health.people >= s.maxPeople) return { key: "full", tone: "warn" };
  if ((s.health.usage?.cpuPct ?? 0) >= 80) return { key: "busy", tone: "warn" };
  return { key: "healthy", tone: "ok" };
}

export function ServerBadge({ server }: { server: Server }) {
  const { t } = useI18n();
  const s = serverState(server);
  return <Badge tone={s.tone}>{t(`meet.serverStates.${s.key}`)}</Badge>;
}

export const serverName = (servers: Server[] | null | undefined, id: string | undefined, builtin: string) => {
  const s = servers?.find((x) => x.id === id);
  return s ? (s.builtin ? builtin : s.name) : "";
};

export const loadDepartments = (signal: AbortSignal) =>
  api.get<Page<Department>>("/departments", undefined, signal).then((p) => p.items, () => [] as Department[]);
export const loadGroups = (signal: AbortSignal) =>
  api.get<Page<GroupRow>>("/groups", { pageSize: 200 }, signal).then((p) => p.items.filter((g) => g.kind !== "everyone"), () => [] as GroupRow[]);

/** Several of a list, as removable tags with a menu to add more. */
export function Tags({ label, add, value, options, onChange, disabled, icon = "users" }: {
  label: string; add: string; value: string[]; options: { value: string; label: string }[]; onChange: (next: string[]) => void; disabled?: boolean; icon?: "users" | "building-2";
}) {
  const { t } = useI18n();
  const rest = options.filter((o) => !value.includes(o.value));
  return (
    <div className="flex max-w-420 flex-wrap items-center justify-end gap-6 max-md:justify-start">
      <ul aria-label={label} className="contents">
        {value.map((id) => {
          const name = options.find((o) => o.value === id)?.label ?? t("meet.unknown");
          return (
            <li key={id} className="flex h-28 items-center gap-6 rounded-pill bg-lav-soft ps-10 pe-6 text-small">
              <Icon name={icon} size={14} className="text-violet" /><bdi>{name}</bdi>
              {!disabled && <button type="button" aria-label={t("meet.removeOne", { name })} onClick={() => onChange(value.filter((x) => x !== id))} className="rounded-pill p-2 hover:bg-lav"><Icon name="x" size={14} /></button>}
            </li>
          );
        })}
      </ul>
      {!disabled && rest.length > 0 && <Select aria-label={add} value="" className="w-200" onChange={(e) => e.target.value && onChange([...value, e.target.value])} options={[{ value: "", label: add }, ...rest]} />}
      {value.length === 0 && (disabled || rest.length === 0) && <span className="text-small text-muted">{t("meet.noneChosen")}</span>}
    </div>
  );
}

/** Radio choices in a column at the end of a row. */
export function Radios<V extends string>({ label, value, options, onChange, disabled }: { label: string; value: V; options: { value: V; label: string; hint?: string }[]; onChange: (v: V) => void; disabled?: boolean }) {
  return (
    <div role="radiogroup" aria-label={label} className="flex flex-col gap-8">
      {options.map((o) => (
        <label key={o.value} className={cx("flex items-start gap-10 text-small", disabled && "opacity-45")}>
          <input type="radio" name={label} checked={o.value === value} disabled={disabled} onChange={() => onChange(o.value)}
            className={cx("mt-1 size-18 shrink-0 appearance-none rounded-pill bg-surface focus-visible:outline-3 focus-visible:outline-lav-deep", o.value === value ? "border-6 border-ink" : "border-1 border-line-2")} />
          <span>{o.label}{o.hint && <span className="block text-caption text-muted">{o.hint}</span>}</span>
        </label>
      ))}
    </div>
  );
}
