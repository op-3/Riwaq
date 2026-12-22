import { useState } from "react";
import { useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, ButtonLink, Card, DataList, Dialog, Icon, IconTile, Menu, SettingRow, Switch, TwoLine, type Tone } from "@riwaq/ui";
import { APP_ICON, AppHead, useAppNames } from "../components/apps-parts";
import { ConfirmInstall, RemoveApp } from "../components/app-install";
import { catalogName, isPart, unmet } from "../components/catalog";
import { requestKey, useAgentNames } from "../components/monitoring-parts";
import { api, type AppDetails, type CatalogApp, type CatalogView, type Health, type ManagedService, type Operation } from "../lib/api";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/app";

/** The app, and beside it what the release offers and how its services run. Those two come from Riwaq Agent: without it, or without the right to see them, the page says less. */
export async function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  const [app, center, health] = await Promise.all([
    api.get<AppDetails>(`/apps/${params.id}`, undefined, request.signal),
    api.get<CatalogView>("/app-center", undefined, request.signal).catch(() => null),
    api.get<Health>("/monitoring/health", undefined, request.signal).catch(() => null),
  ]);
  return { app, center, health };
}

const HEALTH: Record<ManagedService["state"], Tone> = { running: "ok", starting: "info", unhealthy: "bad", stopped: "neutral" };

export default function AppPage({ loaderData: { app, center, health } }: Route.ComponentProps) {
  const { t, format, lang } = useI18n();
  const names = useAppNames();
  const services = useAgentNames();
  const may = useMe().permissions.apps, editable = may?.change === "all";
  const entry = center?.apps.find((a) => a.id === app.id);
  const parts = entry ? center!.apps.filter((a) => isPart(a) && a.id.startsWith(`${app.id}-`)) : [];
  const [installing, setInstalling] = useState<CatalogApp | null>(null), [removing, setRemoving] = useState<CatalogApp | null>(null);
  const idle = !(center?.last && (center.last.state === "running" || center.last.state === "waiting"));
  const { busy, run } = useAction();
  const [turnOff, setTurnOff] = useState(false);
  const name = names.app(app.id);
  const set = (state: AppDetails["state"], done: string) => run(() => api.put(`/apps/${app.id}/state`, { state }), done);
  return (
    <>
      <AppHead app={app} actions={!app.core && entry && idle && (may?.create === "all" || may?.delete === "all") && (
        <Menu label={t("center.more")} items={[
          ...(may.create === "all" ? [{ label: t("center.repair"), icon: "wrench" as const, onSelect: () => setInstalling(entry) }] : []),
          ...(may.delete === "all" && app.id !== "drive" ? [{ label: t("center.remove"), icon: "trash-2" as const, danger: true, onSelect: () => setRemoving(entry) }] : []),
        ]} />
      )} />
      <div className="flex flex-col gap-16">
        {app.state === "off" && <Alert tone="warn" title={t("iapp.isOff", { name })}>{t("iapp.isOffHint")}</Alert>}
        <div className="grid grid-cols-1 items-start gap-16 lg:grid-cols-2">
          <Card title={t("iapp.aboutTitle")}>
            <DataList rows={[
              [t("iapp.version"), app.version ? <bdi dir="ltr">{app.version}</bdi> : <span className="text-muted">{t("iapp.notReported")}</span>],
              [t("iapp.installed"), format.date(app.installedAt)],
              [t("iapp.peopleWithAccess"), app.core ? t(`iapp.coreAccess.${app.id === "admin" ? "admin" : "everyone"}`) : format.number(app.people ?? 0)],
            ]} />
          </Card>
          <Card title={t("iapp.maintenance")}>
            {app.core ? <p className="text-body text-muted">{t("iapp.coreFixed", { name })}</p> : (
              <>
                <SettingRow title={t("iapp.maintenanceMode")} hint={`${t("iapp.maintenanceHint", { name })}${app.id === "meet" ? `. ${t("center.meet.offNotice")}` : ""}`}>
                  <Switch label={t("iapp.maintenanceMode")} checked={app.state === "maintenance"} disabled={!editable || busy || app.state === "off"}
                    onChange={(on) => void set(on ? "maintenance" : "on", t(on ? "iapp.maintenanceOn" : "iapp.maintenanceOff"))} />
                </SettingRow>
                <SettingRow title={t(app.state === "off" ? "iapp.turnOnTitle" : "iapp.turnOffTitle")} hint={t("iapp.turnOffHint")}>
                  {editable && (app.state === "off"
                    ? <Button kind="secondary" loading={busy} onClick={() => void set("on", t("iapp.turnedOn", { name }))}>{t("iapp.turnOn")}</Button>
                    : <Button kind="secondary" onClick={() => setTurnOff(true)}>{t("iapp.turnOff")}</Button>)}
                </SettingRow>
              </>
            )}
          </Card>
          {entry && health && (
            <Card title={t("center.servicesTitle")}>
              <ul className="flex flex-col gap-14">
                {[entry, ...parts.filter((p) => p.installed)].flatMap((a) => a.services).map((name) => {
                  const s = health.services.find((x) => x.name === name);
                  return (
                    <li key={name} className="flex items-center justify-between gap-12 text-body">
                      <span className="min-w-0 font-medium">{services.service(name)}<span className="ms-8 text-small font-regular text-muted"><bdi dir="ltr">{name}</bdi></span></span>
                      {s ? <Badge tone={HEALTH[s.state]}>{t(`monitor.serviceStates.${s.state}`)}</Badge> : <span className="text-small text-muted">{t("center.notMeasured")}</span>}
                    </li>
                  );
                })}
              </ul>
            </Card>
          )}
          {parts.length > 0 && (
            <Card title={t("center.parts")}>
              {parts.map((p) => {
                const needs = unmet(p, center!.apps);
                return (
                  <SettingRow key={p.id} title={catalogName(p, p.id, lang)} hint={needs.length > 0 && !p.installed ? t("center.needs", { name: needs.map((n) => catalogName(n, n.id, lang)).join(t("monitor.comma")) }) : p.summary[lang] || p.summary.en}>
                    {p.installed ? may?.delete === "all" && idle && <Button kind="secondary" onClick={() => setRemoving(p)}>{t("center.remove")}<span className="sr-only"> <bdi>{catalogName(p, p.id, lang)}</bdi></span></Button>
                      : may?.create === "all" && idle && <Button kind="secondary" disabled={needs.length > 0} onClick={() => setInstalling(p)}>{t("center.install")}<span className="sr-only"> <bdi>{catalogName(p, p.id, lang)}</bdi></span></Button>}
                  </SettingRow>
                );
              })}
              {!idle && center?.last && <ButtonLink kind="ghost" to={`/monitoring/agent/operations/${center.last.id}`}>{t("center.follow")}</ButtonLink>}
            </Card>
          )}
          {app.needs.length > 0 && (
            <Card title={t("iapp.needsTitle")}>
              <ul className="flex flex-col gap-12">
                {app.needs.map((n) => (
                  <li key={n.id} className="flex items-center justify-between gap-12">
                    <TwoLine lead={<IconTile icon={APP_ICON[n.id] ?? "server"} size={34} />} title={<bdi>{names.need(n.id)}</bdi>} sub={n.version && t("iapp.orLater", { version: n.version })} />
                    {n.met === null ? <span className="text-small text-muted">{t("iapp.notChecked")}</span> : <Icon name={n.met ? "circle-check" : "circle-alert"} size={20} label={t(n.met ? "iapp.met" : "iapp.notMet")} className={n.met ? "text-ok" : "text-bad"} />}
                  </li>
                ))}
              </ul>
            </Card>
          )}
        </div>
      </div>
      {installing && center && (installing.installed
        ? <Repair app={installing} onClose={() => setInstalling(null)} />
        : <ConfirmInstall app={installing} view={center} choice={{ with: [], host: "" }} onClose={() => setInstalling(null)} />)}
      {removing && center && <RemoveApp app={removing} apps={center.apps} onClose={() => setRemoving(null)} />}
      {turnOff && <TurnOff app={app} name={name} onClose={() => setTurnOff(false)} />}
    </>
  );
}

/** Installs again what is there: images, settings and services are put right, and data and secrets stay. */
function Repair({ app, onClose }: { app: CatalogApp; onClose: () => void }) {
  const { t, lang } = useI18n();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  const [key] = useState(requestKey);
  const submit = async () => {
    let op: Operation | undefined;
    if (await run(async () => { op = await api.post<Operation>(`/app-center/${app.id}/install`, { host: "", with: [], mediaAddress: "", backup: false, key }); }, "") && op) void navigate(`/monitoring/agent/operations/${op.id}`);
  };
  return (
    <Dialog icon="wrench" title={t("center.repairAsk", { name: catalogName(app, app.id, lang) })} description={t("center.repairHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("center.repair")}</Button></>}>
      {failure}
    </Dialog>
  );
}

function TurnOff({ app, name, onClose }: { app: AppDetails; name: string; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const submit = async () => { if (await run(() => api.put(`/apps/${app.id}/state`, { state: "off" }), t("iapp.turnedOff", { name }))) onClose(); };
  return (
    <Dialog icon="power" tone="warn" title={t("iapp.turnOffAsk", { name })} description={t("iapp.turnOffWarning", { count: app.people ?? 0 })} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("iapp.turnOffName", { name })}</Button></>}>
      {failure}
      {app.id === "meet" && <p className="text-body">{t("center.meet.offNotice")}</p>}
    </Dialog>
  );
}
