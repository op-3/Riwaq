import { useState } from "react";
import { useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, ButtonLink, Card, Dialog, IconTile, Progress, UptimeBars, type IconName, type Tone } from "@riwaq/ui";
import { MonitoringTop, NoAgent, Stale, requestKey, steady, useAgentNames, useRefresh, useWhole } from "../components/monitoring-parts";
import { api, type Health, type HealthHistory, type ManagedService, type Operation } from "../lib/api";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/monitoring";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  // The history is extra: when Prometheus or the request fails, the page shows the live state alone.
  const [health, history] = await Promise.all([
    steady("health", () => api.get<Health>("/monitoring/health", undefined, request.signal), request.signal),
    api.get<HealthHistory>("/monitoring/history", undefined, request.signal).catch(() => null),
  ]);
  return { ...health, history };
}

/** A share of time running as a bar: full, partly down, down, or not measured. */
const barOf = (v: number | null) => (v === null ? "none" : v >= 0.999 ? "ok" : v > 0 ? "warn" : "bad");

const ICON: Record<string, IconName> = { postgres: "database", valkey: "layers", keycloak: "key-round", caddy: "network", agent: "bot", rustfs: "hard-drive", "drive-preview": "file-text", admin: "layout-grid" };
const TONE: Record<ManagedService["state"], Tone> = { running: "ok", starting: "info", unhealthy: "warn", stopped: "bad" };

export default function Monitoring({ loaderData: { data: h, stale, history } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useAgentNames();
  const whole = useWhole();
  const [restarting, setRestarting] = useState<ManagedService | null>(null);
  useRefresh(h.running ? 2000 : 10_000);
  const connected = h.agent.state === "connected";
  const off = h.services.filter((s) => s.state !== "running");
  const r = h.resources;
  const used = (v: { totalBytes: number; availableBytes: number }) => v.totalBytes > 0 ? (v.totalBytes - v.availableBytes) / v.totalBytes : 0;
  const tiles: { label: string; value: string | null; note?: string; share?: number }[] = [
    { label: t("monitor.cpu"), value: r?.cpu ? format.percent(r.cpu.usedPercent / 100) : null, note: r?.cpu ? t("monitor.cores", { n: format.number(r.cpu.cores) }) : undefined, share: r?.cpu?.usedPercent },
    { label: t("monitor.memory"), value: r?.memory ? format.percent(used(r.memory)) : null, note: r?.memory ? t("monitor.ofTotal", { used: format.bytes(r.memory.totalBytes - r.memory.availableBytes), total: format.bytes(r.memory.totalBytes) }) : undefined, share: r?.memory ? used(r.memory) * 100 : undefined },
    { label: t("monitor.disk"), value: r?.disk ? format.percent(used(r.disk)) : null, note: r?.disk ? t("monitor.ofTotal", { used: format.bytes(r.disk.totalBytes - r.disk.availableBytes), total: format.bytes(r.disk.totalBytes) }) : undefined, share: r?.disk ? used(r.disk) * 100 : undefined },
    { label: t("monitor.network"), value: r?.network ? t("monitor.perSecond", { n: format.bytes(r.network.receivedBytesPerSecond + r.network.sentBytesPerSecond) }) : null, note: r?.network ? t("monitor.inOut", { received: format.bytes(r.network.receivedBytesPerSecond), sent: format.bytes(r.network.sentBytesPerSecond) }) : undefined },
  ];
  return (
    <>
      <title>{`${t("monitor.health")} · Riwaq Admin`}</title>
      <MonitoringTop />
      <Stale stale={stale} />
      {!connected ? <Card><NoAgent agent={h.agent} /></Card> : (
        <>
          <Card dark className="p-28">
            <div className="flex flex-wrap items-start justify-between gap-16">
              <div className="min-w-0">
                <h2 className="text-section">{off.length === 0 ? t("monitor.allRunning") : t("monitor.needAttention", { n: format.number(off.length), total: format.number(h.services.length) })}</h2>
                <p className="mt-4 text-small text-on-dark-muted">{t("monitor.checked", { when: h.checkedAt ? format.ago(h.checkedAt) : "" })}</p>
              </div>
              {off.length > 0 && <Badge tone="warn">{off.map((s) => names.service(s.name)).join(t("monitor.comma"))}</Badge>}
            </div>
            <dl className="mt-24 grid grid-cols-2 gap-20 lg:grid-cols-4">
              {tiles.map((x) => (
                <div key={x.label} className="min-w-0">
                  <dt className="text-caption text-on-dark-muted">{x.label}</dt>
                  <dd className="mt-4">
                    {x.value === null ? <span className="text-small text-on-dark-muted">{t("monitor.notMeasured")}</span> : (
                      <>
                        <span className="whitespace-nowrap text-number-md"><bdi>{x.value}</bdi></span>
                        {x.share !== undefined && <Progress label={x.label} value={x.share} tone={x.share >= 90 ? "bad" : "lav"} className="mt-8 bg-white/15" />}
                        {x.note && <span className="mt-6 block text-caption text-on-dark-muted"><bdi>{x.note}</bdi></span>}
                      </>
                    )}
                  </dd>
                </div>
              ))}
            </dl>
          </Card>
          {h.running && (
            <div className="mt-16">
              <Alert tone="info" title={t("monitor.runningNow", { what: names.operation(h.running) })}
                action={whole("agent") ? <ButtonLink kind="secondary" to={`/monitoring/agent/operations/${h.running.id}`}>{t("monitor.open")}</ButtonLink> : undefined} />
            </div>
          )}
          <h2 className="mb-12 mt-24 text-card">{t("monitor.managed")}</h2>
          <ul className="grid gap-16 md:grid-cols-2 lg:grid-cols-3">
            {h.services.map((s) => (
              <li key={s.name} className="flex min-w-0 flex-col rounded-lg bg-surface p-20">
                <div className="flex items-start justify-between gap-12">
                  <div className="flex min-w-0 items-center gap-12">
                    <IconTile icon={ICON[s.name] ?? "server"} size={40} tone={s.state === "stopped" ? "bad" : s.state === "unhealthy" ? "warn" : "lav"} />
                    <div className="min-w-0">
                      <h3 className="truncate font-medium"><bdi>{names.service(s.name)}</bdi></h3>
                      <p className="truncate text-caption text-muted"><bdi dir="ltr">{s.name}</bdi></p>
                    </div>
                  </div>
                  <Badge tone={TONE[s.state]}>{t(`monitor.serviceStates.${s.state}`)}</Badge>
                </div>
                {history?.available && (() => {
                  const bars = history.services[s.name] ?? Array<null>(16).fill(null);
                  const measured = bars.filter((v): v is number => v !== null);
                  const up = measured.length ? measured.reduce((a, b) => a + b, 0) / measured.length : null;
                  return (
                    <div className="mt-16">
                      <UptimeBars states={bars.map(barOf)} label={up === null ? `${names.service(s.name)}: ${t("monitor.noData")}` : t("monitor.history", { name: names.service(s.name), up: format.percent(up, 1) })} />
                    </div>
                  );
                })()}
                <p className="mt-16 flex justify-between gap-12 text-small text-muted"><span>
                  {s.state === "stopped" ? t("monitor.stoppedSince", { when: format.ago(s.since) }) : t("monitor.upSince", { when: format.ago(s.since) })}
                  {s.state === "stopped" && s.exitCode !== null && <> · {t("monitor.exitCode", { n: format.number(s.exitCode) })}</>}
                  {s.state === "running" && !s.health && <> · {t("monitor.noCheck")}</>}
                  </span>
                  {history?.median[s.name] !== undefined && <span className="shrink-0">{t("monitor.median", { ms: t("monitor.ms", { n: format.number(Math.round(history.median[s.name]! * 1000)) }) })}</span>}
                </p>
                <div className="mt-auto flex items-center justify-between gap-12 pt-14">
                  <span className="text-caption text-muted">{s.restarts > 0 ? t("monitor.restarts", { n: format.number(s.restarts) }) : ""}</span>
                  {s.restartable && whole("monitoring", "change") && (
                    <Button kind="secondary" icon="rotate-ccw" disabled={Boolean(h.running)} onClick={() => setRestarting(s)} aria-label={t("monitor.restartOne", { name: names.service(s.name) })}>
                      {t("monitor.restart")}
                    </Button>
                  )}
                </div>
              </li>
            ))}
          </ul>
          {history?.available ? <p className="mt-16 text-small text-muted">{t("monitor.measured")}</p> : (
            <div className="mt-16"><Alert tone="info" title={t("monitor.noHistory")}>{t("monitor.noHistoryHint")}</Alert></div>
          )}
        </>
      )}
      {restarting && <Restart service={restarting} onClose={() => setRestarting(null)} />}
    </>
  );
}

function Restart({ service, onClose }: { service: ManagedService; onClose: () => void }) {
  const { t } = useI18n();
  const names = useAgentNames(), whole = useWhole();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  const [key] = useState(requestKey);
  const name = names.service(service.name);
  const submit = async () => {
    let op: Operation | undefined;
    if (await run(async () => { op = await api.post<Operation>(`/monitoring/services/${service.name}/restart`, { key }); }, t("monitor.restartAsked", { name })) && op) {
      onClose();
      if (whole("agent")) void navigate(`/monitoring/agent/operations/${op.id}`);
    }
  };
  return (
    <Dialog icon="rotate-ccw" tone="warn" title={t("monitor.restartAsk", { name })} description={t("monitor.restartHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" icon="rotate-ccw" loading={busy}>{t("monitor.restart")}</Button></>}>
      {failure}
      {service.followers.length > 0 && <Alert tone="info" title={t("monitor.followers", { names: service.followers.map(names.service).join(t("monitor.comma")) })} />}
    </Dialog>
  );
}
