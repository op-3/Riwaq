import { useState } from "react";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, ButtonLink, Card, Dialog, Field, PageTitle, PasswordInput, Segmented, TextInput } from "@riwaq/ui";
import { SettingsTabs } from "../components/settings-parts";
import { Header } from "../components/header";
import { api, type MailSettings, type MailTemplates } from "../lib/api";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/settings-email";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const [saved, templates] = await Promise.all([api.get<MailSettings>("/settings/mail", undefined, request.signal), api.get<MailTemplates>("/settings/mail/templates", undefined, request.signal)]);
  return { saved, templates: templates.templates };
}

const PORTS = { starttls: "587", tls: "465", none: "25" };

export default function EmailSettings({ loaderData: { saved, templates } }: Route.ComponentProps) {
  const { t } = useI18n();
  const me = useMe();
  const editable = me.permissions.settings?.change === "all";
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const start = { host: saved.host, port: String(saved.port), security: saved.security, username: saved.username, fromAddress: saved.fromAddress, fromName: saved.fromName };
  const [form, setForm] = useState(start);
  const [password, setPassword] = useState<string | null>(null); // null keeps the stored one
  const [testing, setTesting] = useState(false);
  const dirty = password !== null || (Object.keys(form) as (keyof typeof form)[]).some((k) => form[k] !== start[k]);
  const set = (key: keyof typeof form) => (e: { target: { value: string } }) => { touch(key); setForm({ ...form, [key]: e.target.value }); };

  const save = async () => {
    if (await run(() => api.put("/settings/mail", { ...form, port: Number(form.port) || 0, password }), t("people.saved"))) setPassword(null);
  };

  return (
    <>
      <title>{`${t("settings.email")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("settings.title")} /></Header>
      <form noValidate onSubmit={(e) => { e.preventDefault(); void save(); }}>
        <SettingsTabs actions={editable && <Button type="submit" loading={busy} disabled={!dirty}>{t("shell.save")}</Button>} />
        <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
        <Card title={t("settings.sending")} action={<Badge tone={saved.configured ? "info" : "warn"}>{t(saved.configured ? "settings.setUp" : "settings.notSetUp")}</Badge>}>
          <div className="flex flex-col gap-16">
            {failure}
            {!saved.configured && <Alert title={t("settings.why")} />}
            <div className="grid gap-16 md:grid-cols-[1fr_140px]">
              <Field label={t("settings.server")} error={fieldError("host")}><TextInput ltr value={form.host} onChange={set("host")} disabled={!editable} autoComplete="off" /></Field>
              <Field label={t("settings.port")} error={fieldError("port")}><TextInput ltr inputMode="numeric" value={form.port} onChange={set("port")} disabled={!editable} /></Field>
            </div>
            <fieldset disabled={!editable} className="flex flex-col items-start gap-6">
              <legend className="mb-6 text-small text-muted">{t("settings.encryption")}</legend>
              <Segmented label={t("settings.encryption")} value={form.security} onChange={(security) => {
                touch("security");
                // Follow the usual port, unless the administrator typed another one.
                setForm({ ...form, security, port: Object.values(PORTS).includes(form.port) ? PORTS[security] : form.port });
              }} options={[{ value: "starttls", label: "STARTTLS" }, { value: "tls", label: "TLS" }, { value: "none", label: t("settings.none") }]} />
              {fieldError("security") ? <p className="text-caption text-bad">{fieldError("security")}</p> : form.security === "none" && <p className="text-caption text-warn">{t("settings.noneHint")}</p>}
            </fieldset>
            <div className="grid gap-16 md:grid-cols-2">
              <Field label={t("settings.username")} error={fieldError("username")} hint={t("settings.usernameHint")}><TextInput ltr value={form.username} onChange={set("username")} disabled={!editable} autoComplete="off" /></Field>
              <Field label={t("settings.password")} error={fieldError("password")} hint={saved.hasPassword && password === null ? t("settings.passwordKept") : undefined}>
                <PasswordInput value={password ?? ""} onChange={(e) => { touch("password"); setPassword(e.target.value || null); }} disabled={!editable || !form.username} autoComplete="new-password" />
              </Field>
              <Field label={t("settings.fromAddress")} error={fieldError("fromAddress")}><TextInput ltr type="email" value={form.fromAddress} onChange={set("fromAddress")} disabled={!editable} /></Field>
              <Field label={t("settings.fromName")} error={fieldError("fromName")}><TextInput value={form.fromName} onChange={set("fromName")} disabled={!editable} /></Field>
            </div>
            {editable && saved.configured && (
              <div className="flex flex-wrap items-center gap-12">
                <Button kind="secondary" icon="send" disabled={dirty} onClick={() => setTesting(true)}>{t("settings.test")}</Button>
                {dirty && <span className="text-caption text-muted">{t("settings.saveFirst")}</span>}
              </div>
            )}
          </div>
        </Card>
        <Card title={t("templates.title")}>
          <ul>
            {templates.map((x) => (
              <li key={x.id} className="flex items-center justify-between gap-12 border-b border-line py-12 first:pt-0 last:border-0 last:pb-0">
                <span className="min-w-0"><span className="block text-small font-medium">{t(`templates.names.${x.id}`)}</span>
                  <span className="block text-small text-muted">{t(x.langs.ar.custom || x.langs.en.custom ? "templates.changed" : "templates.standard")}</span></span>
                <ButtonLink kind="ghost" icon="pencil" to={`/settings/email/templates/${x.id}`}>{t(editable ? "templates.edit" : "templates.view")}<span className="sr-only">: {t(`templates.names.${x.id}`)}</span></ButtonLink>
              </li>
            ))}
          </ul>
          <p className="mt-14 text-small text-muted">{t("templates.others")}</p>
        </Card>
        </div>
      </form>
      {testing && <TestEmail to={me.email} onClose={() => setTesting(false)} />}
    </>
  );
}

function TestEmail({ to, onClose }: { to: string; onClose: () => void }) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ ok: boolean; title: string } | null>(null);
  const send = async () => {
    setBusy(true);
    setResult(null);
    const started = performance.now();
    try {
      await api.post("/settings/mail/test", {});
      setResult({ ok: true, title: t("settings.accepted", { seconds: ((performance.now() - started) / 1000).toFixed(1) }) });
    } catch (error) {
      const key = error instanceof ApiError ? `error.${error.code}` : "state.offlineHint", text = t(key);
      setResult({ ok: false, title: text === key ? t("state.errorHint") : text });
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog title={t("settings.testTitle")} description={t("settings.testHint", { email: to })} onClose={onClose} onSubmit={send}
      footer={<><Button kind="ghost" onClick={onClose}>{t("audit.close")}</Button><Button type="submit" icon="send" loading={busy}>{t(result ? "settings.again" : "settings.test")}</Button></>}>
      {result && <div role="status"><Alert tone={result.ok ? "ok" : "bad"} title={result.title}>{t(result.ok ? "settings.acceptedHint" : "settings.failedHint")}</Alert></div>}
    </Dialog>
  );
}
