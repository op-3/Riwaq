import { useEffect, useState } from "react";
import { useNavigate, useRevalidator } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Badge, Button, Card, Dialog, PageTitle } from "@riwaq/ui";
import { Header } from "../components/header";
import { EventBoxes, Outcome, SecretDialog, WebhookFields } from "../components/webhook-parts";
import { api, type WebhookDetail, type WebhookList } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/settings-integration";

export async function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  const [hook, list] = await Promise.all([
    api.get<WebhookDetail>(`/settings/webhooks/${params.id}`, undefined, request.signal),
    api.get<WebhookList>("/settings/webhooks", undefined, request.signal),
  ]);
  return { hook, events: list.events };
}

export default function Integration({ loaderData: { hook, events } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const change = useCan()("settings", "change");
  const navigate = useNavigate();
  const { revalidate } = useRevalidator();
  const { busy, run, fieldError, touch } = useAction();
  const [name, setName] = useState(hook.name);
  const [url, setUrl] = useState(hook.url);
  const [chosen, setChosen] = useState(hook.events);
  const [secret, setSecret] = useState<{ value: string; fresh: boolean } | null>(null);
  const [asking, setAsking] = useState<"replace" | "remove" | null>(null);
  const dirty = name !== hook.name || url !== hook.url || [...chosen].sort().join() !== [...hook.events].sort().join();
  const waiting = hook.deliveries.some((d) => d.state === "waiting" && d.attempts === 0);
  useEffect(() => { // a post that was just queued is sent within seconds
    if (!waiting) return;
    const timer = setInterval(() => void revalidate(), 2000);
    return () => clearInterval(timer);
  }, [waiting, revalidate]);
  const last = hook.deliveries[0];
  const show = async () => { let v = ""; if (await run(async () => { v = (await api.post<{ secret: string }>(`/settings/webhooks/${hook.id}/secret/show`, {})).secret; }, "")) setSecret({ value: v, fresh: false }); };
  const replace = async () => { let v = ""; if (await run(async () => { v = (await api.post<{ secret: string }>(`/settings/webhooks/${hook.id}/secret`, {})).secret; }, "")) { setAsking(null); setSecret({ value: v, fresh: true }); } };
  const remove = async () => { await run(async () => { await api.delete(`/settings/webhooks/${hook.id}`); await navigate("/settings/integrations"); }, t("hooks.removed", { name: hook.name })); };
  const note = (d: WebhookDetail["deliveries"][number]) => {
    const parts = [format.when(d.createdAt)];
    if (d.state === "sent" && d.ms !== null) parts.push(t("hooks.took", { ms: d.ms }));
    if (d.state === "sent" && d.attempts > 1) parts.push(t("hooks.tries", { count: d.attempts }));
    if (d.state === "waiting" && d.attempts > 0) parts.push(t("hooks.again", { when: format.when(d.runAfter) }));
    if (d.state === "waiting" && d.attempts === 0) parts.push(t("hooks.sending"));
    if (d.state === "failed") parts.push(t("hooks.gaveUp", { count: d.attempts }));
    return parts.join(t("hooks.sep"));
  };
  return (
    <>
      <title>{`${hook.name} · Riwaq Admin`}</title>
      <Header>
        <PageTitle title={<bdi>{hook.name}</bdi>} parent={{ to: "/settings/integrations", label: t("hooks.title") }}
          badge={!hook.enabled ? <Badge tone="neutral">{t("hooks.off")}</Badge> : !last ? undefined : last.state === "sent" ? <Badge tone="ok">{t("hooks.working")}</Badge> : last.state === "failed" ? <Badge tone="bad">{t("hooks.failing")}</Badge> : <Badge tone="warn">{t("hooks.retrying")}</Badge>} />
      </Header>
      {change && (
        <div className="mb-16 flex flex-wrap justify-end gap-8">
          <Button kind="secondary" icon="send" disabled={busy || dirty || !hook.enabled} onClick={() => void run(() => api.post(`/settings/webhooks/${hook.id}/test`, {}), t("hooks.testQueued"))}>{t("hooks.sendTest")}</Button>
          <Button loading={busy} disabled={!dirty} onClick={() => void run(() => api.put(`/settings/webhooks/${hook.id}`, { name, url, events: chosen }), t("notices.saved"))}>{t("notices.save")}</Button>
        </div>
      )}
      <div className="grid items-start gap-16 lg:grid-cols-2">
        <Card>
          <div className="flex flex-col gap-18">
            <WebhookFields name={name} url={url} setName={setName} setUrl={setUrl} fieldError={fieldError} touch={touch} disabled={!change} />
            <fieldset>
              <legend className="mb-12 text-small text-muted">{t("hooks.sendWhen")}</legend>
              <EventBoxes all={events} value={chosen} disabled={!change} onChange={(v) => { setChosen(v); touch("events"); }} />
              {fieldError("events") && <p role="alert" className="mt-8 text-small text-bad">{fieldError("events")}</p>}
            </fieldset>
            {change && (
              <div className="flex flex-wrap items-center justify-between gap-12 border-t border-line pt-16">
                <div className="min-w-0"><p className="text-small font-medium">{t("hooks.secret")}</p><p className="text-small text-muted">{t("hooks.secretAbout")}</p></div>
                <div className="flex gap-8">
                  <Button kind="secondary" icon="eye" disabled={busy} onClick={() => void show()}>{t("hooks.show")}</Button>
                  <Button kind="secondary" icon="refresh-cw" disabled={busy} onClick={() => setAsking("replace")}>{t("hooks.replace")}</Button>
                </div>
              </div>
            )}
          </div>
        </Card>
        <Card title={t("hooks.recent")}>
          {hook.deliveries.length === 0 ? <p className="text-small text-muted">{t("hooks.nothingYet")}</p> : (
            <ul>
              {hook.deliveries.map((d) => (
                <li key={d.id} className="flex items-center justify-between gap-12 border-b border-line py-12 first:pt-0 last:border-0 last:pb-0">
                  <span className="min-w-0"><span className="block truncate text-small font-medium"><bdi dir="ltr">{d.event}</bdi></span><span className="block truncate text-small text-muted">{note(d)}</span></span>
                  {d.state === "waiting" && d.attempts === 0 ? <Badge tone="neutral">{t("hooks.queued")}</Badge> : <Outcome state={d.state} status={d.status} error={d.lastError} />}
                </li>
              ))}
            </ul>
          )}
        </Card>
      </div>
      {change && <div className="mt-16"><Button kind="danger" icon="trash-2" onClick={() => setAsking("remove")}>{t("hooks.remove")}</Button></div>}
      {secret && <SecretDialog secret={secret.value} fresh={secret.fresh} onClose={() => setSecret(null)} />}
      {asking === "replace" && (
        <Dialog icon="refresh-cw" tone="warn" title={t("hooks.replaceAsk")} description={t("hooks.replaceHint")} onClose={() => setAsking(null)} onSubmit={replace}
          footer={<><Button kind="ghost" onClick={() => setAsking(null)}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("hooks.replace")}</Button></>} />
      )}
      {asking === "remove" && (
        <Dialog icon="trash-2" tone="bad" title={t("hooks.removeAsk", { name: hook.name })} description={t("hooks.removeHint")} onClose={() => setAsking(null)} onSubmit={remove}
          footer={<><Button kind="ghost" onClick={() => setAsking(null)}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("hooks.remove")}</Button></>} />
      )}
    </>
  );
}
