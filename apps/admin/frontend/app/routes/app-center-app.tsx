import { useState } from "react";
import { data, useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Badge, Button, ButtonLink, Card, Checkbox, DataList, Dialog, Field, Icon, PageTitle, TextInput } from "@riwaq/ui";
import { CatalogIcon, catalogName, catalogSummary } from "../components/catalog";
import { Header } from "../components/header";
import { NoAgent, Stale, requestKey, steady, useAgentNames, useRefresh } from "../components/monitoring-parts";
import { useMe } from "../lib/me";
import { api, type CatalogApp, type CatalogView, type Operation } from "../lib/api";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/app-center-app";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return steady("app-center", () => api.get<CatalogView>("/app-center", undefined, request.signal), request.signal);
}

const MB = 1024 * 1024;

export default function AppCenterApp({ params, loaderData: { data: v, stale } }: Route.ComponentProps) {
  const { t, format, lang } = useI18n();
  const me = useMe();
  const [asking, setAsking] = useState(false);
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
  const ready = checks.every((c) => c.ok === true);
  const may = me.permissions.apps?.create === "all";
  return (
    <>
      <title>{`${name} · Riwaq Admin`}</title>
      <Header><PageTitle title={<bdi>{name}</bdi>} parent={{ to: "/apps/center", label: t("center.title") }} /></Header>
      <Stale stale={stale} />
      {v.agent.state !== "connected" || !a ? <Card><NoAgent agent={v.agent} /></Card> : (
        <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1.75fr)_minmax(0,1fr)]">
          <div className="flex flex-col gap-16">
            <Card>
              <div className="flex flex-wrap items-center gap-20">
                <CatalogIcon id={a.id} size={96} />
                <div className="min-w-0 flex-1">
                  <h2 className="text-page">{catalogSummary(a, lang) || name}</h2>
                  <p className="mt-4 text-body text-muted">{t("center.by")}</p>
                </div>
                {a.installed
                  ? <ButtonLink kind="secondary" icon="settings" to={`/apps/${a.id}`}>{t("center.manage")}</ButtonLink>
                  : running
                    ? <ButtonLink kind="secondary" to={`/monitoring/agent/operations/${running.id}`}>{t("center.follow")}</ButtonLink>
                    : may && <Button icon="download" onClick={() => setAsking(true)}>{t("center.install")}</Button>}
              </div>
            </Card>
            <Card title={t("center.whatHappens")}>
              <ul className="flex flex-col gap-12 text-body">
                {[t("center.happensImage"), t("center.happensServices", { n: format.number(a.services.length) }), t("center.happensSignIn"), t("center.happensAccess")].map((line) => (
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
      {asking && a && <ConfirmInstall app={a} view={v} onClose={() => setAsking(false)} />}
    </>
  );
}

/** Asks before installing: what it downloads and adds, where it will be, and whether to back up first. */
function ConfirmInstall({ app, view, onClose }: { app: CatalogApp; view: CatalogView; onClose: () => void }) {
  const { t, format, lang } = useI18n();
  const names = useAgentNames(), me = useMe();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  const [key] = useState(requestKey);
  // A backup first needs the right to make one; the server checks it too.
  const mayBackUp = me.permissions.backup?.create === "all";
  const [backup, setBackup] = useState(mayBackUp);
  const [host, setHost] = useState(view.suggested ?? "");
  const name = catalogName(app, app.id, lang);
  const own = view.layout === "subdomains";
  const submit = async () => {
    let op: Operation | undefined;
    if (await run(async () => { op = await api.post<Operation>(`/app-center/${app.id}/install`, { host: own ? host : "", backup, key }); }, "") && op) void navigate(`/monitoring/agent/operations/${op.id}`);
  };
  return (
    <Dialog icon="download" width={520} title={t("center.confirmTitle", { name, version: app.version })} description={t("center.confirmHint")}
      onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("center.install")}</Button></>}>
      {failure}
      <DataList rows={[
        [t("center.download"), format.bytes(app.size)],
        [t("center.adds"), app.services.map((s) => names.service(s)).join(t("monitor.comma"))],
        ...(own ? [] : [[t("center.address"), <bdi key="a" dir="ltr">{`${view.address ?? ""}${app.path}`}</bdi>] as [string, React.ReactNode]]),
      ]} />
      {own && (
        <Field label={t("center.address")} hint={t("center.addressHint")} className="mt-16">
          <TextInput ltr required value={host} onChange={(e) => setHost(e.target.value)} placeholder="drive.example.com" autoComplete="off" spellCheck={false} autoFocus />
        </Field>
      )}
      <div className="mt-16">
        <Checkbox checked={backup} onChange={setBackup} disabled={!mayBackUp} label={t("center.backupFirst")} />
      </div>
    </Dialog>
  );
}
