import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Dialog, Field, PasswordInput, Select, TextInput } from "@riwaq/ui";
import { api } from "../lib/api";
import type { Server, ServerEvent, ServerGroup } from "../lib/meet";
import { useAction } from "../lib/use-action";

type Test = { ok: boolean; ms?: number; error?: string };

/** What happened to servers, newest first. */
export function ServerEvents({ events, named }: { events: ServerEvent[]; named?: boolean }) {
  const { t, format } = useI18n();
  const text = (e: ServerEvent) => {
    const name = e.serverId === "builtin" ? t("meet.builtinServer") : e.serverName;
    const what = e.kind === "state" ? t(`meet.se.state_${String(e.data?.state)}`) : e.kind === "moved" ? t("meet.se.moved", { count: Number(e.data?.meetings ?? 0) }) : t(`meet.se.${e.kind}`);
    return named ? t("meet.se.named", { name, what }) : what;
  };
  if (events.length === 0) return <p className="text-small text-muted">{t("meet.noEvents")}</p>;
  return <ol className="flex flex-col gap-12 text-small">{events.map((e) => <li key={e.id} className="grid gap-x-18 md:grid-cols-[170px_minmax(0,1fr)]"><time dateTime={e.at} className="text-muted">{format.dateTime(e.at)}</time><span>{text(e)}</span></li>)}</ol>;
}

export function TestResult({ test }: { test: Test }) {
  const { t } = useI18n();
  return test.ok ? <Alert tone="ok" title={t("meet.s.testOk", { n: test.ms ?? 0 })} /> : <Alert tone="bad" title={t("meet.s.testFailed")}>{t(`meet.s.test_${test.error}`)}</Alert>;
}

/** Adds or changes a media server. A new one is tested as soon as it is saved, and stays only if the person keeps it. */
export function EditServer({ server, groups, onClose }: { server: Server | null; groups: ServerGroup[]; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const own = !!server?.builtin; // installed with Meet: its address and key are the installation's
  const [v, setV] = useState({ name: server?.name ?? "", url: server?.url ?? "", apiUrl: server?.apiUrl ?? "", apiKey: server?.apiKey ?? "", apiSecret: "", group: server?.group ?? "", priority: String(server?.priority ?? 100), maxPeople: String(server?.maxPeople ?? ""), metricsUrl: server?.metricsUrl ?? "" });
  const [test, setTest] = useState<Test | null>(null), [id, setId] = useState(server?.id ?? "");
  const set = (key: keyof typeof v, value: string) => { touch(key); setTest(null); setV({ ...v, [key]: value }); };
  const save = () => void run(async () => {
    // Pages and Meet reach most servers at the same address: the second one is only for when they don't.
    const body = { ...v, apiUrl: v.apiUrl || v.url.replace(/^wss:/, "https:"), priority: Number(v.priority) || 0, maxPeople: Number(v.maxPeople) || 0 };
    let at = id;
    if (at) await api.put(`/meet/servers/${at}`, body);
    else { at = (await api.post<{ id: string }>("/meet/servers", body)).id; setId(at); }
    const result = await api.post<Test>(`/meet/servers/${at}/test`);
    setTest(result);
    return result;
  }, (r) => (r.ok ? t("meet.s.saved") : ""));
  const field = (key: keyof typeof v, hint?: string, more?: React.InputHTMLAttributes<HTMLInputElement>) => (
    <Field label={t(`meet.s.${key}`)} hint={hint} error={fieldError(key) && t(`meet.s.bad_${key}`)}><TextInput value={v[key]} onChange={(e) => set(key, e.target.value)} {...more} /></Field>
  );
  return (
    <Dialog width={560} icon="server" title={t(server ? "meet.s.editTitle" : "meet.s.addTitle")} description={t(own ? "meet.s.ownHint" : "meet.s.addHint")} onClose={onClose} onSubmit={test?.ok ? onClose : save}
      footer={<><Button kind="ghost" onClick={onClose}>{t(test ? "meet.close" : "shell.cancel")}</Button><Button type="submit" loading={busy}>{t(test?.ok ? "meet.done" : "meet.s.saveTest")}</Button></>}>
      {failure}
      {test && <TestResult test={test} />}
      {!own && field("name", undefined, { autoFocus: true, maxLength: 80 })}
      {!own && field("url", t("meet.s.urlHint"), { dir: "ltr", placeholder: "wss://media-2.example.org" })}
      <div className="grid gap-12 md:grid-cols-2">
        {!own && field("apiKey", undefined, { dir: "ltr", autoComplete: "off" })}
        {!own && <Field label={t("meet.s.apiSecret")} hint={server ? t("meet.s.secretKeep") : undefined} error={fieldError("apiSecret") && t("meet.s.bad_apiSecret")}><PasswordInput autoComplete="new-password" value={v.apiSecret} onChange={(e) => set("apiSecret", e.target.value)} /></Field>}
        <Field label={t("meet.group")}><Select value={v.group} onChange={(e) => set("group", e.target.value)} options={[{ value: "", label: t("meet.s.noGroup") }, ...groups.map((g) => ({ value: g.name, label: g.name }))]} /></Field>
        {field("maxPeople", t("meet.s.maxPeopleHint"), { inputMode: "numeric", dir: "ltr" })}
      </div>
      <details className="text-small">
        <summary className="cursor-pointer py-6 font-medium">{t("meet.s.more")}</summary>
        <div className="mt-10 flex flex-col gap-16">
          {!own && field("apiUrl", t("meet.s.apiUrlHint"), { dir: "ltr", placeholder: "http://10.0.0.12:7880" })}
          {!own && field("metricsUrl", t("meet.s.metricsUrlHint"), { dir: "ltr", placeholder: "http://10.0.0.12:6789/metrics" })}
          {field("priority", t("meet.s.priorityHint"), { inputMode: "numeric", dir: "ltr" })}
        </div>
      </details>
    </Dialog>
  );
}
