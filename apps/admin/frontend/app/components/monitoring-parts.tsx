import absent from "@riwaq/assets/illustrations/no-connection.svg";
import alert from "@riwaq/assets/illustrations/service-alert.svg";
import { useEffect, type ReactNode } from "react";
import { useRevalidator } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, PageTitle, StateMessage, Tabs, type Tone } from "@riwaq/ui";
import type { AgentConnection, Operation } from "../lib/api";
import { useCan, useMe } from "../lib/me";
import { Header } from "./header";

/** The server is one thing: a permission limited to a department does not reach it. */
export function useWhole() {
  const me = useMe();
  return (area: "monitoring" | "agent" | "logs", action: "view" | "change" = "view") => me.permissions[area]?.[action] === "all";
}

/** The heading and tabs of Monitoring. Only the pages that exist, and that this person may open. */
export function MonitoringTop({ actions }: { actions?: ReactNode }) {
  const { t } = useI18n();
  const can = useCan(), whole = useWhole();
  return (
    <>
      <Header><PageTitle title={t("nav.monitoring")} /></Header>
      <Tabs label={t("nav.monitoring")} actions={actions} items={[
        ...(whole("monitoring") ? [{ to: "/monitoring", label: t("monitor.health"), end: true }, { to: "/monitoring/metrics", label: t("monitor.metrics") }] : []),
        ...(whole("logs") ? [{ to: "/monitoring/logs", label: t("logs.title") }] : []),
        ...(can("audit", "view") ? [{ to: "/audit", label: t("audit.title") }] : []),
        ...(whole("agent") ? [{ to: "/monitoring/agent", label: t("monitor.agent") }] : []),
      ]} />
    </>
  );
}

export function AgentTop({ actions }: { actions?: ReactNode }) {
  const { t } = useI18n();
  const whole = useWhole();
  return (
    <>
      <Header><PageTitle title={t("monitor.agentName")} parent={{ to: whole("monitoring") ? "/monitoring" : "/monitoring/agent", label: t("nav.monitoring") }} /></Header>
      <Tabs label={t("monitor.agentName")} actions={actions} items={[{ to: "/monitoring/agent", label: t("security.overview"), end: true }, { to: "/monitoring/agent/operations", label: t("monitor.operations") }, { to: "/monitoring/agent/settings", label: t("monitor.settingsTab") }]} />
    </>
  );
}

/** Shown in place of the page when the Agent can't be asked. Nothing is guessed in that case. */
export function NoAgent({ agent }: { agent: AgentConnection }) {
  const { t } = useI18n();
  return agent.state === "absent"
    ? <StateMessage art={absent} title={t("monitor.absent")}>{t("monitor.absentHint")}</StateMessage>
    : <StateMessage art={alert} title={t("monitor.unreachable")}>{t("monitor.unreachableHint")}</StateMessage>;
}

const last = new Map<string, unknown>();

/**
 * Loads a page that refreshes itself. While a service restarts (Admin's own database among them) a request can
 * fail for a moment. A refresh then keeps what the page showed last and says that it is out of date, instead of
 * being replaced by an error; a first load waits and tries again for up to half a minute. Anything else, or a
 * longer outage, is an error as usual.
 */
/** A failure that passes: no connection, or Admin or the web server restarting. */
export const passing = (error: unknown) => error instanceof TypeError || (error instanceof ApiError && (error.status === 502 || error.status === 503 || error.status === 504));

export async function steady<T>(key: string, load: () => Promise<T>, signal?: AbortSignal): Promise<{ data: T; stale: boolean }> {
  for (let attempt = 1; ; attempt++) {
    try {
      const data = await load();
      last.set(key, data);
      return { data, stale: false };
    } catch (error) {
      if (!passing(error) || signal?.aborted) throw error;
      if (last.has(key)) return { data: last.get(key) as T, stale: true };
      if (attempt >= 20) throw error;
      await new Promise((done) => setTimeout(done, 1500));
    }
  }
}

export function Stale({ stale }: { stale: boolean }) {
  const { t } = useI18n();
  return stale ? <div className="mb-16"><Alert tone="warn" title={t("monitor.stale")}>{t("monitor.staleHint")}</Alert></div> : null;
}

/** Loads the page's data again every few seconds while it is open and visible. */
export function useRefresh(ms: number) {
  const { revalidate } = useRevalidator();
  useEffect(() => {
    const timer = setInterval(() => { if (!document.hidden) void revalidate(); }, ms);
    return () => clearInterval(timer);
  }, [ms, revalidate]);
}

/** Names in the reader's words: a known service or step is translated, an unknown one is shown as the Agent names it. */
export function useAgentNames() {
  const { t, format } = useI18n();
  const known = (key: string, fallback: string, params?: Record<string, string>) => { const text = t(key, params); return text === key ? fallback : text; };
  const service = (name: string) => known(`monitor.services.${name.replaceAll("-", "_")}`, name);
  return {
    service,
    step: (name: string) => known(`monitor.steps.${name.replaceAll(".", "_")}`, name),
    operation: (o: Pick<Operation, "kind" | "params">) => known(`monitor.kinds.${o.kind.replaceAll(".", "_")}`, o.kind, { service: service(o.params?.service ?? "") }),
    failure: (f: { code: string; detail: string }) => known(`monitor.failures.${f.code}`, f.detail),
    took: (from?: string, to?: string) => {
      if (!from) return "";
      const s = Math.max(0, Math.round(((to ? new Date(to).getTime() : Date.now()) - new Date(from).getTime()) / 1000));
      if (s < 1) return t("monitor.underSecond");
      return s < 90 ? t("monitor.seconds", { n: format.number(s) }) : t("monitor.minutes", { n: format.number(Math.round(s / 60)) });
    },
  };
}

const STATE: Record<Operation["state"], Tone> = { waiting: "neutral", running: "info", done: "ok", failed: "bad" };

export function OperationState({ state }: { state: Operation["state"] }) {
  const { t } = useI18n();
  return <Badge tone={STATE[state]}>{t(`monitor.states.${state}`)}</Badge>;
}

/** A new key for each request: a repeated click or a retried connection then starts one operation, not two. */
export const requestKey = () => crypto.randomUUID();
