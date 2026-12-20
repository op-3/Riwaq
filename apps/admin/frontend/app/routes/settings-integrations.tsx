import empty from "@riwaq/assets/illustrations/empty-list.svg";
import { useState } from "react";
import { Link } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Badge, Button, Card, Dialog, IconTile, PageTitle, StateMessage, Switch, Table, TwoLine, type IconName } from "@riwaq/ui";
import { Header } from "../components/header";
import { SettingsTabs } from "../components/settings-parts";
import { EventBoxes, Outcome, SecretDialog, WebhookFields } from "../components/webhook-parts";
import { api, type Directory, type MailSettings, type Webhook, type WebhookList } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/settings-integrations";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const [hooks, mail, directories] = await Promise.all([
    api.get<WebhookList>("/settings/webhooks", undefined, request.signal),
    api.get<MailSettings>("/settings/mail", undefined, request.signal).catch(() => null),
    api.get<Page<Directory>>("/directories", undefined, request.signal).catch(() => null), // needs the sign-in permission
  ]);
  return { hooks, mail, directories: directories?.items ?? null };
}

export default function Integrations({ loaderData: { hooks, mail, directories } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const change = useCan()("settings", "change");
  const { busy, run } = useAction();
  const [adding, setAdding] = useState(false);
  const [secret, setSecret] = useState<string | null>(null);
  const flip = (w: Webhook, enabled: boolean) => run(() => api.put(`/settings/webhooks/${w.id}`, { name: w.name, url: w.url, events: w.events, enabled }), t(enabled ? "hooks.switchedOn" : "hooks.switchedOff", { name: w.name }));
  return (
    <>
      <title>{`${t("hooks.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("settings.title")} /></Header>
      <SettingsTabs actions={change && <Button icon="plus" onClick={() => setAdding(true)}>{t("hooks.add")}</Button>} />
      <div className="mb-16 grid gap-16 md:grid-cols-2 lg:grid-cols-3">
        {(directories ?? []).map((d) => (
          <Service key={d.id} to={`/sign-in/directories/${d.id}`} icon="network" name={d.name} about={t("hooks.directoryFor")}
            state={!d.enabled ? "off" : d.lastError ? "bad" : d.syncedAt ? "ok" : "waiting"} />
        ))}
        {mail && <Service to="/settings/email" icon="mail" name={t("hooks.mailServer")} about={t("hooks.mailFor")} state={mail.configured ? "set" : "none"} />}
      </div>
      <Card title={t("hooks.webhooks")}>
        <Table flat label={t("hooks.webhooks")} rows={hooks.items} rowKey={(w) => w.id}
          empty={<StateMessage art={empty} title={t("hooks.none")}>{t("hooks.noneHint")}</StateMessage>}
          columns={[
            { key: "address", header: t("hooks.address"), className: "max-md:w-full max-md:max-w-0", cell: (w) => (
              <TwoLine lead={<IconTile icon="webhook" size={38} />} title={<Link to={`/settings/integrations/${w.id}`} className="hover:underline"><bdi dir="ltr">{w.url}</bdi></Link>} sub={<bdi>{w.name}</bdi>} />) },
            { key: "when", header: t("hooks.sendsWhen"), secondary: true, cell: (w) => w.events.map((e) => t(`hooks.short.${e.replace(".", "_")}`)).join(t("hooks.and")) },
            { key: "last", header: t("hooks.lastDelivery"), secondary: true, cell: (w) => w.last
              ? <span className="inline-flex items-center gap-8 whitespace-nowrap"><Outcome state={w.last.state} status={w.last.status} error={w.last.error} /><span className="text-muted">{format.when(w.last.at)}</span></span>
              : <span className="text-muted">{t("hooks.nothingYet")}</span> },
            { key: "on", header: "", cell: (w) => <Switch label={t("hooks.onFor", { name: w.name })} checked={w.enabled} disabled={!change || busy} onChange={(on) => void flip(w, on)} /> },
          ]} />
      </Card>
      <p className="mt-16 text-small text-muted">{t("hooks.limits")}</p>
      {adding && <Add events={hooks.events} onClose={() => setAdding(false)} onMade={(s) => { setAdding(false); setSecret(s); }} />}
      {secret && <SecretDialog fresh secret={secret} onClose={() => setSecret(null)} />}
    </>
  );
}

function Service({ to, icon, name, about, state }: { to: string; icon: IconName; name: string; about: string; state: "ok" | "bad" | "off" | "waiting" | "set" | "none" }) {
  const { t } = useI18n();
  const tone = ({ ok: "ok", set: "ok", bad: "bad", off: "neutral", waiting: "warn", none: "warn" } as const)[state];
  return (
    <Link to={to} className="block rounded-xl bg-surface p-20 hover:shadow-raised">
      <span className="flex items-start justify-between gap-12"><IconTile icon={icon} size={40} /><Badge tone={tone}>{t(`hooks.service.${state}`)}</Badge></span>
      <span className="mt-14 block truncate text-card"><bdi>{name}</bdi></span>
      <span className="block text-small text-muted">{about}</span>
    </Link>
  );
}

function Add({ events, onClose, onMade }: { events: string[]; onClose: () => void; onMade: (secret: string) => void }) {
  const { t } = useI18n();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [chosen, setChosen] = useState<string[]>([]);
  const submit = async () => {
    let secret = "";
    if (await run(async () => { secret = (await api.post<{ secret: string }>("/settings/webhooks", { name, url, events: chosen })).secret; }, "")) onMade(secret);
  };
  return (
    <Dialog icon="webhook" title={t("hooks.add")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("hooks.add")}</Button></>}>
      {failure}
      <WebhookFields name={name} url={url} setName={setName} setUrl={setUrl} fieldError={fieldError} touch={touch} />
      <fieldset>
        <legend className="mb-12 text-small text-muted">{t("hooks.sendWhen")}</legend>
        <EventBoxes all={events} value={chosen} onChange={(v) => { setChosen(v); touch("events"); }} />
        {fieldError("events") && <p role="alert" className="mt-8 text-small text-bad">{fieldError("events")}</p>}
      </fieldset>
    </Dialog>
  );
}
