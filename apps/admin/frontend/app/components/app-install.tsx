import { useState } from "react";
import { useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Card, Checkbox, ChoiceCard, DataList, Dialog, Field, SettingRow, Switch, TextInput } from "@riwaq/ui";
import { api, type CatalogApp, type CatalogView, type Operation } from "../lib/api";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import { catalogName, isPart } from "./catalog";
import { requestKey, useAgentNames } from "./monitoring-parts";

/** What is chosen before an installation is confirmed. host: not given means it is asked for in the confirmation. */
export type InstallChoice = { with: string[]; host?: string; mediaAddress?: string };

const IPV4 = /^(\d{1,3}\.){3}\d{1,3}$/;

/** What Riwaq Meet asks before it is installed: its address, where media goes, and its optional parts. */
export function MeetSetup({ app, view, onCancel, onDone }: { app: CatalogApp; view: CatalogView; onCancel: () => void; onDone: (c: InstallChoice) => void }) {
  const { t, format, lang } = useI18n();
  const own = view.layout === "subdomains";
  const part = (id: string) => view.apps.find((a) => a.id === id);
  const drive = Boolean(part("drive")?.installed);
  const [host, setHost] = useState(app.suggested ?? "");
  const [here, setHere] = useState(true);
  const [media, setMedia] = useState(view.mediaAddress ?? "");
  const [record, setRecord] = useState(drive), [captions, setCaptions] = useState(false);
  const [bad, setBad] = useState(false);
  const recording = record && here && drive;
  const size = (id: string) => format.bytes(part(id)?.size ?? 0);
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!IPV4.test(media.trim())) { setBad(true); return; }
    onDone({ host: own ? host : "", mediaAddress: media.trim(), with: [here && "meet-media", recording && "meet-recording", captions && "meet-captions"].filter((x): x is string => Boolean(x)) });
  };
  return (
    <form onSubmit={submit}>
      <Card>
        {own ? (
          <Field label={t("center.address")} hint={t("center.addressHint")}>
            <TextInput ltr required value={host} onChange={(e) => setHost(e.target.value)} placeholder="meet.example.com" autoComplete="off" spellCheck={false} />
          </Field>
        ) : <DataList rows={[[t("center.address"), <bdi key="a" dir="ltr">{`${view.address ?? ""}${app.path}`}</bdi>]]} />}
        <fieldset className="mt-24">
          <legend className="text-small font-medium">{t("center.meet.media")}</legend>
          <p className="mb-12 text-small text-muted">{t("center.meet.mediaHint")}</p>
          <div className="grid gap-12 md:grid-cols-2">
            <ChoiceCard name="media" checked={here} onChange={() => setHere(true)} title={t("center.meet.here")} hint={t("center.meet.hereHint", { size: size("meet-media") })} />
            <ChoiceCard name="media" checked={!here} onChange={() => setHere(false)} title={t("center.meet.own")} hint={t("center.meet.ownHint")} />
          </div>
        </fieldset>
        <Field label={t("center.meet.publicAddress")} hint={t(view.mediaAddress ? "center.meet.publicFound" : "center.meet.publicHint")} error={bad ? t("center.meet.publicBad") : undefined} className="mt-24">
          <TextInput ltr required value={media} onChange={(e) => { setMedia(e.target.value); setBad(false); }} placeholder="203.0.113.24" inputMode="decimal" autoComplete="off" spellCheck={false} />
        </Field>
        <div className="mt-24 border-t border-line pt-16">
          <SettingRow title={t("center.meet.recording")} hint={!drive ? t("center.meet.recordingNeedsDrive") : !here ? t("center.meet.recordingNeedsMedia") : t("center.meet.recordingHint", { size: size("meet-recording") })}>
            <Switch label={t("center.meet.recording")} checked={recording} disabled={!drive || !here} onChange={setRecord} />
          </SettingRow>
          <SettingRow title={catalogName(part("meet-captions"), "meet-captions", lang)} hint={t("center.meet.captionsHint", { size: size("meet-captions") })}>
            <Switch label={catalogName(part("meet-captions"), "meet-captions", lang)} checked={captions} onChange={setCaptions} />
          </SettingRow>
        </div>
      </Card>
      <div className="mt-16"><Alert tone="info" title={t("center.meet.portsTitle")}>{t("center.meet.ports")}</Alert></div>
      <div className="mt-16 flex justify-end gap-12">
        <Button kind="ghost" onClick={onCancel}>{t("shell.cancel")}</Button><Button type="submit">{t("center.continue")}</Button>
      </div>
    </form>
  );
}

/** Asks before installing: what it downloads and adds, where it will be, and whether to back up first. */
export function ConfirmInstall({ app, view, choice, onClose }: { app: CatalogApp; view: CatalogView; choice: InstallChoice; onClose: () => void }) {
  const { t, format, lang } = useI18n();
  const names = useAgentNames(), me = useMe();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  const [key] = useState(requestKey);
  // A backup first needs the right to make one; the server checks it too.
  const mayBackUp = me.permissions.backup?.create === "all";
  const [backup, setBackup] = useState(mayBackUp);
  const [host, setHost] = useState(choice.host ?? app.suggested ?? "");
  const name = catalogName(app, app.id, lang);
  const own = view.layout === "subdomains" && !isPart(app), ask = own && choice.host === undefined;
  const all = [app, ...view.apps.filter((a) => choice.with.includes(a.id))];
  const submit = async () => {
    let op: Operation | undefined;
    const body = { host: own ? host : "", with: choice.with, mediaAddress: choice.mediaAddress ?? "", backup, key };
    if (await run(async () => { op = await api.post<Operation>(`/app-center/${app.id}/install`, body); }, "") && op) void navigate(`/monitoring/agent/operations/${op.id}`);
  };
  const row = (label: string, value: React.ReactNode): [string, React.ReactNode] => [label, value];
  return (
    <Dialog icon="download" width={520} title={t("center.confirmTitle", { name, version: app.version })} description={t("center.confirmHint")}
      onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("center.install")}</Button></>}>
      {failure}
      <DataList rows={[
        row(t("center.download"), format.bytes(all.reduce((n, a) => n + a.size, 0))),
        row(t("center.adds"), all.flatMap((a) => a.services).map((s) => names.service(s)).join(t("monitor.comma"))),
        ...(ask || isPart(app) ? [] : [row(t("center.address"), <bdi dir="ltr">{own ? host : `${view.address ?? ""}${app.path}`}</bdi>)]),
        ...(choice.mediaAddress ? [row(t("center.meet.publicAddress"), <bdi dir="ltr">{choice.mediaAddress}</bdi>)] : []),
      ]} />
      {ask && (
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

/** Asks before removing. Keeping the data is the choice already made; deleting it has to be typed. */
export function RemoveApp({ app, apps, onClose }: { app: CatalogApp; apps: CatalogApp[]; onClose: () => void }) {
  const { t, lang } = useI18n();
  const me = useMe();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  const [key] = useState(requestKey);
  const [gone, setGone] = useState(false), [typed, setTyped] = useState("");
  const mayBackUp = me.permissions.backup?.create === "all";
  const [backup, setBackup] = useState(mayBackUp);
  const name = catalogName(app, app.id, lang);
  // What needs it leaves with it.
  const going: CatalogApp[] = [];
  for (const a of apps) if (a.installed && a.id !== app.id && a.needs?.some((n) => n === app.id || going.some((g) => g.id === n))) going.push(a);
  const submit = async () => {
    let op: Operation | undefined;
    if (await run(async () => { op = await api.post<Operation>(`/app-center/${app.id}/remove`, { deleteData: gone, backup, key }); }, "") && op) void navigate(`/monitoring/agent/operations/${op.id}`);
  };
  return (
    <Dialog icon="trash-2" tone="bad" width={520} title={t("center.removeAsk", { name })} description={t(isPart(app) ? "center.removePartHint" : "center.removeHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy} disabled={gone && typed.trim() !== name}>{t("center.removeName", { name })}</Button></>}>
      {failure}
      {going.length > 0 && <Alert tone="warn" title={t("center.removeToo", { names: going.map((g) => catalogName(g, g.id, lang)).join(t("monitor.comma")) })} />}
      {app.id === "meet-captions" || !isPart(app) ? (
        <div className="grid gap-12">
          <ChoiceCard name="data" checked={!gone} onChange={() => setGone(false)} title={t("center.keepData")} hint={t(isPart(app) ? "center.keepModels" : "center.keepDataHint")} />
          <ChoiceCard name="data" checked={gone} onChange={() => setGone(true)} title={t("center.deleteData")} hint={t(isPart(app) ? "center.deleteModels" : "center.deleteDataHint")} />
        </div>
      ) : null}
      {gone && <Field label={t("center.typeName", { name })}><TextInput required value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" spellCheck={false} /></Field>}
      <Checkbox checked={backup} onChange={setBackup} disabled={!mayBackUp} label={t("center.backupBeforeRemoving")} />
    </Dialog>
  );
}
