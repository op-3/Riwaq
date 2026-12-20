import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Card, DataList, Dialog, Icon, IconTile, SettingRow, Switch, TwoLine } from "@riwaq/ui";
import { APP_ICON, AppHead, useAppNames } from "../components/apps-parts";
import { api, type AppDetails } from "../lib/api";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/app";

export const clientLoader = ({ params, request }: Route.ClientLoaderArgs) => api.get<AppDetails>(`/apps/${params.id}`, undefined, request.signal);

export default function AppPage({ loaderData: app }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useAppNames();
  const editable = useMe().permissions.apps?.change === "all";
  const { busy, run } = useAction();
  const [turnOff, setTurnOff] = useState(false);
  const name = names.app(app.id);
  const set = (state: AppDetails["state"], done: string) => run(() => api.put(`/apps/${app.id}/state`, { state }), done);
  return (
    <>
      <AppHead app={app} />
      <div className="flex flex-col gap-16">
        {app.state === "off" && <Alert tone="warn" title={t("iapp.isOff", { name })}>{t("iapp.isOffHint")}</Alert>}
        <div className="grid grid-cols-1 items-start gap-16 lg:grid-cols-2">
          <Card title={t("iapp.aboutTitle")}>
            <DataList rows={[
              [t("iapp.version"), app.version ? <bdi dir="ltr">{app.version}</bdi> : <span className="text-muted">{t("iapp.notReported")}</span>],
              [t("iapp.installed"), format.date(app.installedAt)],
              [t("iapp.peopleWithAccess"), app.core ? t(`iapp.coreAccess.${app.id === "admin" ? "admin" : "everyone"}`) : format.number(app.people ?? 0)],
            ]} />
            <p className="mt-16 text-small text-muted">{t("iapp.notMeasured")}</p>
          </Card>
          <Card title={t("iapp.maintenance")}>
            {app.core ? <p className="text-body text-muted">{t("iapp.coreFixed", { name })}</p> : (
              <>
                <SettingRow title={t("iapp.maintenanceMode")} hint={t("iapp.maintenanceHint", { name })}>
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
      {turnOff && <TurnOff app={app} name={name} onClose={() => setTurnOff(false)} />}
    </>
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
    </Dialog>
  );
}
