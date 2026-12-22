import { useState } from "react";
import { data } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, ButtonLink, Card, DataList, Icon, PageTitle } from "@riwaq/ui";
import { ConfirmInstall, MeetSetup, RemoveApp, type InstallChoice } from "../components/app-install";
import { CatalogIcon, catalogName, catalogSummary, isPart, unmet } from "../components/catalog";
import { Header } from "../components/header";
import { NoAgent, Stale, steady, useAgentNames, useRefresh } from "../components/monitoring-parts";
import { useMe } from "../lib/me";
import { api, type CatalogView } from "../lib/api";
import type { Route } from "./+types/app-center-app";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return steady("app-center", () => api.get<CatalogView>("/app-center", undefined, request.signal), request.signal);
}

const MB = 1024 * 1024;

export default function AppCenterApp({ params, loaderData: { data: v, stale } }: Route.ComponentProps) {
  const { t, format, lang } = useI18n();
  const me = useMe();
  const services = useAgentNames();
  const [asking, setAsking] = useState<InstallChoice | null>(null), [setup, setSetup] = useState(false), [removing, setRemoving] = useState(false);
  const running = v.last && (v.last.state === "running" || v.last.state === "waiting") ? v.last : null;
  useRefresh(running ? 3000 : 60_000);
  const a = v.apps.find((x) => x.id === params.id);
  if (v.agent.state === "connected" && !a) throw data(null, { status: 404 });
  const name = catalogName(a, params.id, lang);
  const req = v.requirements, res = v.resources;
  // What the installed release asks of the server, beside what the Agent measures now. Not measured: said so.
  const checks = [
    { label: t("center.cpu"), need: t("center.cores", { n: format.number(req?.cpus ?? 0) }), has: res?.cpu ? t("center.has", { value: format.number(res.cpu.cores) }) : null, ok: res?.cpu ? res.cpu.cores >= (req?.cpus ?? 0) : null },
    { label: t("center.memory"), need: format.bytes((req?.memoryMB ?? 0) * MB), has: res?.memory ? t("center.has", { value: format.bytes(res.memory.totalBytes) }) : null, ok: res?.memory ? res.memory.totalBytes >= (req?.memoryMB ?? 0) * MB : null },
    { label: t("center.disk"), need: format.bytes((req?.diskMB ?? 0) * MB), has: res?.disk ? t("center.has", { value: format.bytes(res.disk.availableBytes) }) : null, ok: res?.disk ? res.disk.availableBytes >= (req?.diskMB ?? 0) * MB : null },
  ];
  const part = Boolean(a && isPart(a)), needs = a ? unmet(a, v.apps) : [];
  // Meet asks where its media goes and which parts to install with it; the rest needs only a confirmation.
  const begin = () => (params.id === "meet" ? setSetup(true) : setAsking({ with: [] }));
  const ready = checks.every((c) => c.ok === true);
  const may = me.permissions.apps?.create === "all", mayRemove = me.permissions.apps?.delete === "all";
  return (
    <>
      <title>{`${name} · Riwaq Admin`}</title>
      <Header><PageTitle title={setup ? t("center.setupTitle", { name }) : <bdi>{name}</bdi>} parent={{ to: "/apps/center", label: t("center.title") }} /></Header>
      <Stale stale={stale} />
      {v.agent.state !== "connected" || !a ? <Card><NoAgent agent={v.agent} /></Card> : setup ? (
        <MeetSetup app={a} view={v} onCancel={() => setSetup(false)} onDone={setAsking} />
      ) : (
        <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1.75fr)_minmax(0,1fr)]">
          <div className="flex flex-col gap-16">
            <Card>
              <div className="flex flex-wrap items-center gap-20">
                <CatalogIcon id={a.id} size={96} />
                <div className="min-w-0 basis-full md:flex-1 md:basis-0">
                  <h2 className="text-page">{catalogSummary(a, lang) || name}</h2>
                  <p className="mt-4 text-body text-muted">{t("center.by")}</p>
                </div>
                {a.installed
                  ? part ? mayRemove && !running && <Button kind="secondary" icon="trash-2" onClick={() => setRemoving(true)}>{t("center.remove")}</Button>
                    : <ButtonLink kind="secondary" icon="settings" to={`/apps/${a.id}`}>{t("center.manage")}</ButtonLink>
                  : running
                    ? <ButtonLink kind="secondary" to={`/monitoring/agent/operations/${running.id}`}>{t("center.follow")}</ButtonLink>
                    : may && <Button icon="download" disabled={needs.length > 0} onClick={begin}>{t("center.install")}</Button>}
              </div>
            </Card>
            {needs.length > 0 && !a.installed && <Alert tone="info" title={t("center.needs", { name: needs.map((n) => catalogName(n, n.id, lang)).join(t("monitor.comma")) })}>{t("center.needsHint")}</Alert>}
            {a.id === "meet" && (
              <Card title={t("center.meet.can")}>
                <ul className="flex flex-col gap-12 text-body">
                  {[t("center.meet.can1"), t("center.meet.can2"), t("center.meet.can3")].map((line) => <li key={line} className="flex gap-10"><Icon name="check" size={20} className="shrink-0 text-violet" />{line}</li>)}
                </ul>
              </Card>
            )}
            <Card title={t("center.whatHappens")}>
              <ul className="flex flex-col gap-12 text-body">
                {[t("center.happensImage"), t(a.database ? "center.happensServices" : "center.happensPart", { count: a.services.length }), ...(part ? [t("center.happensRestart")] : [t("center.happensSignIn"), t("center.happensAccess")])].map((line) => (
                  <li key={line} className="flex gap-10"><Icon name="check" size={20} className="shrink-0 text-violet" />{line}</li>
                ))}
              </ul>
            </Card>
          </div>
          <div className="flex flex-col gap-16">
            <Card title={t("center.server")} action={<Badge tone={ready ? "ok" : checks.some((c) => c.ok === false) ? "warn" : "neutral"}>{t(ready ? "center.ready" : checks.some((c) => c.ok === false) ? "center.below" : "center.notMeasured")}</Badge>}>
              <ul className="flex flex-col gap-14">
                {checks.map((c) => (
                  <li key={c.label} className="flex items-center gap-10 text-body">
                    {c.ok === null ? <Icon name="circle-help" size={20} label={t("center.notMeasured")} className="text-muted" />
                      : <Icon name={c.ok ? "circle-check" : "circle-alert"} size={20} label={t(c.ok ? "center.met" : "center.notMet")} className={c.ok ? "text-ok" : "text-warn"} />}
                    <span className="flex-1 font-medium">{c.label}</span>
                    <span className="text-small text-muted">{c.has ? t("center.needHas", { need: c.need, has: c.has }) : t("center.needOnly", { need: c.need })}</span>
                  </li>
                ))}
              </ul>
              <p className="mt-14 text-small text-muted">{t("center.serverHint", { version: v.release?.version ?? "" })}</p>
            </Card>
            <Card title={t("center.installs")}>
              <ul className="flex flex-col gap-10 text-body">
                {[a, ...(a.id === "meet" ? v.apps.filter((x) => x.needs?.some((n) => n.startsWith("meet"))) : [])].map((x) => x.services.map((s) => (
                  <li key={s} className="flex items-center justify-between gap-12"><span className="font-medium">{services.service(s)}</span><span className="text-small text-muted">{x === a ? <bdi dir="ltr">{s}</bdi> : t("center.optional")}</span></li>
                )))}
              </ul>
              {a.id === "meet" && <p className="mt-14 text-small text-muted">{t("center.meet.ports")}</p>}
            </Card>
            <Card title={t("center.version")}>
              <DataList rows={[
                [t("center.latest"), <bdi key="v" dir="ltr">{a.version}</bdi>],
                [t("center.released"), v.release ? format.date(v.release.published) : "—"],
                [t("center.size"), format.bytes(a.size)],
                [t("center.signature"), t("center.signatureValue")],
              ]} />
            </Card>
          </div>
        </div>
      )}
      {asking && a && <ConfirmInstall app={a} view={v} choice={asking} onClose={() => setAsking(null)} />}
      {removing && a && <RemoveApp app={a} apps={v.apps} onClose={() => setRemoving(false)} />}
    </>
  );
}
