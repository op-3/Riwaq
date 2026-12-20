import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Card, DataList, Switch } from "@riwaq/ui";
import { AgentTop } from "../components/monitoring-parts";
import { api, type AgentView, type UpdatesView } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/agent-settings";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  // The release check belongs to Updates: somebody who may not view Updates sees the rest.
  const [view, updates] = await Promise.all([
    api.get<AgentView>("/agent", undefined, request.signal),
    api.get<UpdatesView>("/updates", undefined, request.signal).catch(() => null),
  ]);
  return { view, updates };
}

/** What the Agent does by itself, and how Admin reaches it. Only the release check is a setting; the rest is fixed. */
export default function AgentSettings({ loaderData: { view, updates } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const may = useCan()("updates", "change");
  const { busy, run } = useAction();
  const saved = updates?.settings.look ?? true;
  const [look, setLook] = useState(saved);
  const a = view.agent;
  return (
    <>
      <title>{`${t("monitor.agentSettings")} · Riwaq Admin`}</title>
      <AgentTop actions={updates && may && <Button disabled={look === saved} loading={busy} onClick={() => void run(() => api.put("/updates/settings", { ...updates.settings, look }), t("updates.saved"))}>{t("shell.save")}</Button>} />
      <div className="grid items-start gap-16 lg:grid-cols-2">
        <Card title={t("monitor.recovery")}>
          <ul className="divide-y divide-line">
            {(["restarts", "rollback", "repair"] as const).map((k) => (
              <li key={k} className="py-14 first:pt-0 last:pb-0">
                <p className="text-small font-medium">{t(`monitor.recoveryItems.${k}.title`)}</p>
                <p className="mt-2 text-small text-muted">{t(`monitor.recoveryItems.${k}.how`)}</p>
              </li>
            ))}
          </ul>
        </Card>
        <Card title={t("monitor.connection")}>
          <DataList rows={[
            [t("monitor.server"), a.name ? <bdi>{a.name}</bdi> : "–"],
            [t("monitor.agentVersion"), a.version ? <bdi>{a.version}</bdi> : "–"],
            [t("monitor.channel"), t("monitor.channelHow")],
            [t("monitor.state"), t(`monitor.connectionStates.${a.state}`)],
            ...(a.startedAt ? [[t("monitor.startedAt"), format.dateTime(a.startedAt)] as [string, string]] : []),
          ]} />
          {updates && (
            <div className="mt-20 flex items-center justify-between gap-16 border-t border-line pt-20">
              <div><p className="text-small font-medium">{t("monitor.look")}</p><p className="mt-2 text-small text-muted">{t("monitor.lookHint")}</p></div>
              <Switch label={t("monitor.look")} checked={look} disabled={!may} onChange={setLook} />
            </div>
          )}
          <div className="mt-20"><Alert tone="info" title={t("monitor.builtInOnly")}>{t("monitor.builtInOnlyHint")}</Alert></div>
        </Card>
      </div>
    </>
  );
}
