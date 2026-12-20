import { useRef, useState } from "react";
import { useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Card, DataList, Dialog, Field, IconButton, PageTitle, PasswordInput, Select, SettingRow, Switch, TextInput, useToast } from "@riwaq/ui";
import { Header } from "../components/header";
import { ProviderStatus, ReadOnlyNote } from "../components/signin-parts";
import { api, type Provider, type ProviderInput } from "../lib/api";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/signin-provider";

export async function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  const kind: Provider["kind"] = new URL(request.url).searchParams.get("kind") === "saml" ? "saml" : "oidc";
  return { kind, saved: params.id === "new" ? null : await api.get<Provider>(`/providers/${params.id}`, undefined, request.signal) };
}

export default function ProviderPage({ loaderData, params }: Route.ComponentProps) {
  return <Editor key={`${params.id}-${loaderData.kind}`} saved={loaderData.saved} kind={loaderData.saved?.kind ?? loaderData.kind} />;
}

const DAY = 86_400_000;
const TEXT = ["name", "issuer", "authUrl", "tokenUrl", "userInfoUrl", "keysUrl", "signOutUrl", "clientId", "entityId", "signInUrl", "emailAttribute"] as const;
type TextKey = (typeof TEXT)[number];

/** A certificate file as the server takes it: PEM text as it is, anything else as base64. */
async function certificateOf(file: File) {
  const bytes = new Uint8Array(await file.arrayBuffer());
  const text = new TextDecoder().decode(bytes);
  if (text.includes("-----BEGIN")) return text;
  let binary = "";
  for (const b of bytes) binary += String.fromCharCode(b);
  return btoa(binary);
}

function Editor({ saved, kind }: { saved: Provider | null; kind: Provider["kind"] }) {
  const { t, format } = useI18n();
  const navigate = useNavigate();
  const toast = useToast();
  const editable = useMe().permissions.signin?.change === "all";
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const reading = useAction("inline");
  const start = {
    name: saved?.name ?? "", enabled: saved?.enabled ?? false, secondStep: saved?.secondStep ?? true, main: saved?.main ?? false,
    issuer: saved?.issuer ?? "", authUrl: saved?.authUrl ?? "", tokenUrl: saved?.tokenUrl ?? "", userInfoUrl: saved?.userInfoUrl ?? "", keysUrl: saved?.keysUrl ?? "", signOutUrl: saved?.signOutUrl ?? "", clientId: saved?.clientId ?? "",
    entityId: saved?.entityId ?? "", signInUrl: saved?.signInUrl ?? "", nameId: saved?.nameId || "email", emailAttribute: saved?.emailAttribute ?? "",
  };
  const [form, setForm] = useState(start);
  const [secret, setSecret] = useState<string | null>(null); // null keeps the stored one
  const [certificates, setCertificates] = useState(saved?.certificates ?? []);
  const [from, setFrom] = useState("");
  const [open, setOpen] = useState(false);
  const metadata = useRef<HTMLInputElement>(null), certificate = useRef<HTMLInputElement>(null);

  const sameCertificates = JSON.stringify(certificates) === JSON.stringify(saved?.certificates ?? []);
  const dirty = secret !== null || !sameCertificates || (Object.keys(form) as (keyof typeof form)[]).some((k) => form[k] !== start[k]);
  const change = <K extends keyof typeof form>(key: K, value: (typeof form)[K]) => { touch(key); setForm((f) => ({ ...f, [key]: value })); };
  const text = (key: TextKey) => ({ value: form[key], disabled: !editable, onChange: (e: { target: { value: string } }) => change(key, e.target.value) });
  const address = (key: TextKey, label: string, hint?: string) => <Field label={label} error={fieldError(key)} hint={hint}><TextInput ltr {...text(key)} autoComplete="off" /></Field>;

  const save = async () => {
    let made: Provider | undefined;
    const body = { ...form, main: form.main && form.enabled, kind, secret, certificates };
    const ok = await run(async () => { made = saved ? await api.put<Provider>(`/providers/${saved.id}`, body) : await api.post<Provider>("/providers", body); }, t(saved ? "people.saved" : "idp.added"));
    if (!ok) return;
    setSecret(null);
    if (made) setCertificates(made.certificates);
    if (!saved && made) void navigate(`/sign-in/providers/external/${made.id}`, { replace: true });
  };
  // Fills the form from the provider's own description. Nothing is stored until the form is saved.
  const read = (body: { from?: string; file?: string }) => reading.run(async () => {
    const found = await api.post<ProviderInput>("/providers/read", { kind, ...body });
    setForm((f) => ({ ...f, ...Object.fromEntries(TEXT.filter((k) => k !== "name" && k !== "clientId" && k !== "emailAttribute").map((k) => [k, found[k] || f[k]])) }));
    if (kind === "saml") setCertificates(found.certificates);
  }, t("idp.readDone"));
  const copy = async (value: string) => {
    try { await navigator.clipboard.writeText(value); toast({ text: t("idp.copied") }); } catch { toast({ tone: "bad", text: t("idp.copyFailed") }); }
  };
  const give = (label: string, value: string | undefined) => value && (
    <Field label={label}>
      <div className="flex items-center gap-8">
        <TextInput ltr readOnly value={value} onFocus={(e) => e.target.select()} className="bg-subtle" />
        <IconButton kind="outline" icon="copy" label={t("idp.copy", { what: label })} onClick={() => void copy(value)} />
      </div>
    </Field>
  );

  const title = saved?.name ?? t(`idp.new.${kind}`);
  const soon = saved?.signing.filter((c) => new Date(c.notAfter).getTime() - Date.now() < 30 * DAY) ?? [];
  const changedCertificates = !sameCertificates;
  return (
    <>
      <title>{`${title} · Riwaq Admin`}</title>
      <form noValidate onSubmit={(e) => { e.preventDefault(); void save(); }}>
        <Header>
          <PageTitle title={title} parent={{ to: "/sign-in/providers", label: t("providers.title") }} badge={saved && <ProviderStatus provider={saved} />} />
        </Header>
        {editable && (
          <div className="mb-18 flex flex-wrap justify-end gap-8">
            {saved?.enabled && saved.give.metadataUrl && <a className="inline-flex h-38 items-center gap-8 rounded-pill bg-surface px-16 text-small font-medium ring-1 ring-line-2 ring-inset hover:bg-subtle" href={saved.give.metadataUrl} target="_blank" rel="noreferrer">{t("idp.metadata")}</a>}
            <Button type="submit" loading={busy} disabled={!!saved && !dirty}>{t(saved ? "shell.save" : "idp.add")}</Button>
          </div>
        )}
        {!editable && <ReadOnlyNote />}
        <div className="flex flex-col gap-16">
          {failure}
          {saved?.status === "failing" && <Alert tone="bad" title={t("idp.failing", { name: saved.name })}>{t(saved.lastError === "invalid_signature" ? "idp.reason.invalid_signature" : "idp.reason.other", { code: saved.lastError })}</Alert>}
          {soon.map((c) => {
            const days = Math.floor((new Date(c.notAfter).getTime() - Date.now()) / DAY);
            return <Alert key={c.fingerprint} tone={days < 0 ? "bad" : "warn"} title={days < 0 ? t("idp.expired") : t("idp.expires", { count: days })}>{t("idp.expiresHint", { name: saved!.name, date: format.date(c.notAfter) })}</Alert>;
          })}
          <div className="grid items-start gap-16 lg:grid-cols-2">
            <Card title={t("idp.fromProvider")}>
              <div className="flex flex-col gap-16">
                <Field label={t("providers.name")} error={fieldError("name")} hint={t("idp.nameHint")}><TextInput {...text("name")} /></Field>
                {editable && (
                  <div className="rounded-lg bg-subtle p-16">
                    {reading.failure && <div className="mb-12">{reading.failure}</div>}
                    <Field label={t(`idp.readFrom.${kind}`)} error={reading.fieldError("from") ?? reading.fieldError("file")} hint={t(`idp.readHint.${kind}`)}>
                      <TextInput ltr value={from} onChange={(e) => { reading.touch("from"); setFrom(e.target.value); }} autoComplete="off" placeholder={kind === "oidc" ? "https://id.example.com" : "https://id.example.com/saml/metadata"} />
                    </Field>
                    <div className="mt-12 flex flex-wrap gap-8">
                      <Button kind="secondary" icon="download" loading={reading.busy} onClick={() => void read({ from })}>{t("idp.read")}</Button>
                      {kind === "saml" && (
                        <>
                          <Button kind="ghost" icon="upload" disabled={reading.busy} onClick={() => metadata.current?.click()}>{t("idp.uploadMetadata")}</Button>
                          <input ref={metadata} type="file" accept=".xml,text/xml,application/xml" className="sr-only" tabIndex={-1} aria-label={t("idp.uploadMetadata")}
                            onChange={async (e) => { const file = e.target.files?.[0]; e.target.value = ""; if (file) await read({ file: await file.text() }); }} />
                        </>
                      )}
                    </div>
                  </div>
                )}
                {kind === "oidc" ? (
                  <>
                    <div className="grid gap-16 md:grid-cols-2">
                      <Field label={t("idp.clientId")} error={fieldError("clientId")} hint={t("idp.clientIdHint")}><TextInput ltr {...text("clientId")} autoComplete="off" /></Field>
                      <Field label={t("idp.secret")} error={fieldError("secret")} hint={saved && secret === null ? t("idp.secretKept") : undefined}>
                        <PasswordInput value={secret ?? ""} onChange={(e) => { touch("secret"); setSecret(e.target.value || null); }} disabled={!editable} autoComplete="new-password" />
                      </Field>
                    </div>
                    {address("issuer", t("idp.issuer"))}
                    {address("authUrl", t("idp.authUrl"))}
                    {address("tokenUrl", t("idp.tokenUrl"))}
                    {address("keysUrl", t("idp.keysUrl"), t("idp.keysHint"))}
                    {address("userInfoUrl", t("idp.userInfoUrl"))}
                    {address("signOutUrl", t("idp.signOutUrl"))}
                  </>
                ) : (
                  <>
                    {address("entityId", t("idp.entityId"))}
                    {address("signInUrl", t("idp.signInUrl"))}
                    {address("signOutUrl", t("idp.signOutUrl"))}
                    <div className="grid gap-16 md:grid-cols-2">
                      <Field label={t("idp.nameId")} error={fieldError("nameId")}>
                        <Select value={form.nameId} disabled={!editable} onChange={(e) => change("nameId", e.target.value === "persistent" ? "persistent" : "email")} options={[{ value: "email", label: t("idp.nameIdEmail") }, { value: "persistent", label: t("idp.nameIdOwn") }]} />
                      </Field>
                      {form.nameId === "persistent" && <Field label={t("idp.emailAttribute")} error={fieldError("emailAttribute")} hint={t("idp.emailAttributeHint")}><TextInput ltr {...text("emailAttribute")} autoComplete="off" placeholder="mail" /></Field>}
                    </div>
                    <div>
                      <h3 className="text-small font-medium">{t("idp.certificates")}</h3>
                      <p className="mt-2 text-small text-muted">{t("idp.certificatesHint")}</p>
                      {changedCertificates
                        ? <p className="mt-8 text-small">{t("idp.certificatesNew", { count: certificates.length })}</p>
                        : saved?.signing.length ? (
                          <ul className="mt-8 flex flex-col gap-8">
                            {saved.signing.map((c) => (
                              <li key={c.fingerprint} className="rounded-lg bg-subtle p-12 text-small">
                                <bdi dir="ltr" className="block break-all font-medium">{c.subject}</bdi>
                                <span className="text-muted">{t("idp.validUntil", { date: format.date(c.notAfter) })}</span>
                                <bdi dir="ltr" className="mt-2 block break-all text-caption text-muted">SHA-256 {c.fingerprint}</bdi>
                              </li>
                            ))}
                          </ul>
                        ) : <p className="mt-8 text-small text-muted">{t("idp.noCertificate")}</p>}
                      {fieldError("certificates") && <p role="alert" className="mt-8 text-caption text-bad">{fieldError("certificates")}</p>}
                      {editable && (
                        <div className="mt-12">
                          <Button kind="secondary" icon="upload" onClick={() => certificate.current?.click()}>{t("idp.uploadCertificate")}</Button>
                          <input ref={certificate} type="file" accept=".pem,.crt,.cer,.der" className="sr-only" tabIndex={-1} aria-label={t("idp.uploadCertificate")}
                            onChange={async (e) => { const file = e.target.files?.[0]; e.target.value = ""; if (file) { touch("certificates"); setCertificates([await certificateOf(file)]); } }} />
                        </div>
                      )}
                    </div>
                  </>
                )}
              </div>
            </Card>
            <div className="flex flex-col gap-16">
              <Card title={t("idp.giveProvider")}>
                {saved ? (
                  <div className="flex flex-col gap-16">
                    {give(t("idp.redirectUrl"), saved.give.redirectUrl)}
                    {give(t("idp.ourEntityId"), saved.give.entityId)}
                    {give(t("idp.replyUrl"), saved.give.replyUrl)}
                    {give(t("idp.metadataUrl"), saved.give.metadataUrl)}
                    {saved.give.metadataUrl && !saved.enabled && <p className="text-caption text-muted">{t("idp.metadataWhenOn")}</p>}
                  </div>
                ) : <p className="text-small text-muted">{t("idp.giveAfterSave")}</p>}
              </Card>
              <Card title={t("idp.signIn")}>
                <SettingRow title={t("idp.enabled")} hint={t("idp.enabledHint")}><Switch label={t("idp.enabled")} checked={form.enabled} disabled={!editable} onChange={(v) => change("enabled", v)} /></SettingRow>
                <SettingRow title={t("idp.main")} hint={t("idp.mainHint")}><Switch label={t("idp.main")} checked={form.main && form.enabled} disabled={!editable || !form.enabled} onChange={(v) => change("main", v)} /></SettingRow>
                <SettingRow title={t("idp.secondStep")} hint={t("idp.secondStepHint")}><Switch label={t("idp.secondStep")} checked={form.secondStep} disabled={!editable} onChange={(v) => change("secondStep", v)} /></SettingRow>
                <p className="mt-12 text-small text-muted">{t("idp.linkingNote")}</p>
              </Card>
              {saved && (
                <Card title={t("providers.state")}>
                  <DataList rows={[
                    [t("idp.linked"), saved.people === null ? t("idp.unknown") : format.number(saved.people)],
                    [t("idp.lastOk"), saved.lastOkAt ? format.dateTime(saved.lastOkAt) : t("providers.never")],
                    [t("idp.lastError"), saved.lastErrorAt ? format.dateTime(saved.lastErrorAt) : t("idp.noError")],
                  ]} />
                </Card>
              )}
              {saved && editable && (
                <Card title={t("idp.remove")}>
                  <p className="text-small text-muted">{t("idp.removeHint")}</p>
                  <div className="mt-12"><Button kind="danger" icon="trash-2" onClick={() => setOpen(true)}>{t("idp.remove")}</Button></div>
                </Card>
              )}
            </div>
          </div>
        </div>
      </form>
      {open && saved && <Remove provider={saved} onClose={() => setOpen(false)} />}
    </>
  );
}

function Remove({ provider, onClose }: { provider: Provider; onClose: () => void }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  // Leave before the data reloads: the page of a provider that is gone would show "not found".
  const submit = async () => { await run(async () => { await api.delete(`/providers/${provider.id}`); await navigate("/sign-in/providers"); }, t("idp.removed")); };
  return (
    <Dialog icon="plug" tone="bad" title={t("idp.removeTitle", { name: provider.name })} description={t("idp.removeWarning", { count: provider.people ?? 0 })} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("idp.remove")}</Button></>}>
      {failure}
    </Dialog>
  );
}
