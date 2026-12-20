import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, Card, Dialog, Field, IconButton, PageTitle, Segmented, Select, SettingRow, Switch, TextArea, TextInput, useToast } from "@riwaq/ui";
import { Header } from "../components/header";
import { ReadOnlyNote, useSignInNames } from "../components/signin-parts";
import { api, type AppMetadata, type ConnectedApp, type ConnectedAppInput, type GroupRow } from "../lib/api";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/signin-app";

export async function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  // Every group can be chosen, so every page of the list is read.
  const allGroups = async () => {
    const all: GroupRow[] = [];
    for (let page = 1; ; page++) {
      const got = await api.get<Page<GroupRow>>("/groups", { page, pageSize: 100 }, request.signal);
      all.push(...got.items);
      if (got.items.length < 100 || all.length >= got.total) return all;
    }
  };
  const [saved, groups] = await Promise.all([params.id === "new" ? null : api.get<ConnectedApp>(`/connected-apps/${params.id}`, undefined, request.signal), allGroups()]);
  return { saved, groups: groups.filter((g) => g.kind !== "everyone") };
}

export default function AppPage({ loaderData, params }: Route.ComponentProps) {
  return <Editor key={params.id} saved={loaderData.saved} groups={loaderData.groups} />;
}

// The secret of an app that was just connected, on its way to that app's page. It lives in memory only: the browser's
// history would keep it, and show it again after a reload.
let fresh: { id: string; secret: string } | null = null;

const DAY = 86_400_000;
const TOKEN = [0, 5, 15, 30, 60], KEEP = [0, 60, 480, 1440];

/** A certificate file as the server takes it: PEM text as it is, anything else as base64. */
async function certificateOf(file: File) {
  const bytes = new Uint8Array(await file.arrayBuffer());
  const text = new TextDecoder().decode(bytes);
  if (text.includes("-----BEGIN")) return text;
  let binary = "";
  for (const b of bytes) binary += String.fromCharCode(b);
  return btoa(binary);
}

function Editor({ saved, groups }: { saved: ConnectedApp | null; groups: GroupRow[] }) {
  const { t, format } = useI18n();
  const navigate = useNavigate();
  const toast = useToast();
  const names = useSignInNames();
  const editable = useMe().permissions.signin?.change === "all";
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const reading = useAction("inline");
  const start: ConnectedAppInput = {
    name: saved?.name ?? "", kind: saved?.kind ?? "oidc", enabled: saved?.enabled ?? true, public: saved?.public ?? false, redirectUrls: saved?.redirectUrls ?? [], tokenMinutes: saved?.tokenMinutes ?? 0, keepMinutes: saved?.keepMinutes ?? 0,
    entityId: saved?.entityId ?? "", replyUrl: saved?.replyUrl ?? "", nameId: saved?.nameId ?? "email", certificate: saved?.certificate ?? "", encrypt: saved?.encrypt ?? false, encryptWith: saved?.encryptWith ?? "", signOutUrl: saved?.signOutUrl ?? "",
    shareProfile: saved?.shareProfile ?? true, shareDepartment: saved?.shareDepartment ?? false, shareGroups: saved?.shareGroups ?? false, sharePhone: saved?.sharePhone ?? false,
    who: saved?.who ?? "everyone", groupId: saved?.groupId ?? null, secondStep: saved?.secondStep ?? false,
  };
  const [form, setForm] = useState(start);
  const [redirects, setRedirects] = useState(start.redirectUrls.join("\n"));
  // The secret arrives once, with the answer that created or replaced it. It is kept in this page's memory only.
  const [secret, setSecret] = useState<string | null>(() => (saved && fresh?.id === saved.id ? fresh.secret : null));
  useEffect(() => { fresh = null; }, []);
  const [dialog, setDialog] = useState<"" | "replace" | "disconnect">("");
  const metadata = useRef<HTMLInputElement>(null), signing = useRef<HTMLInputElement>(null), encryption = useRef<HTMLInputElement>(null);

  const saml = form.kind === "saml";
  const urls = redirects.split("\n").map((u) => u.trim()).filter(Boolean);
  const dirty = redirects !== start.redirectUrls.join("\n") || (Object.keys(form) as (keyof ConnectedAppInput)[]).some((k) => k !== "redirectUrls" && form[k] !== start[k]);
  const change = <K extends keyof ConnectedAppInput>(key: K, value: ConnectedAppInput[K]) => { touch(key); setForm((f) => ({ ...f, [key]: value })); };
  const text = (key: "name" | "entityId" | "replyUrl" | "signOutUrl") => ({ value: form[key], disabled: !editable, onChange: (e: { target: { value: string } }) => change(key, e.target.value) });
  const narrowed = !!saved && saved.enabled && ((form.who !== saved.who && form.who !== "everyone") || (form.who === "group" && form.groupId !== saved.groupId) || (form.secondStep && !saved.secondStep) || !form.enabled);

  const save = async () => {
    let made: ConnectedApp | undefined;
    const body = { ...form, redirectUrls: urls };
    const ok = await run(async () => { made = saved ? await api.put<ConnectedApp>(`/connected-apps/${saved.id}`, body) : await api.post<ConnectedApp>("/connected-apps", body); }, t(saved ? "people.saved" : "capp.added"));
    if (ok && !saved && made) {
      fresh = made.secret ? { id: made.id, secret: made.secret } : null;
      void navigate(`/sign-in/apps/${made.id}`, { replace: true });
    }
  };
  const read = (file: string) => reading.run(async () => {
    const found = await api.post<AppMetadata>("/connected-apps/read", { file });
    setForm((f) => ({ ...f, entityId: found.entityId, replyUrl: found.replyUrl, signOutUrl: found.signOutUrl || f.signOutUrl, nameId: found.nameId, certificate: found.certificate, encryptWith: found.encryptWith, encrypt: f.encrypt && !!found.encryptWith }));
  }, t("capp.imported"));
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
  const upload = (ref: React.RefObject<HTMLInputElement | null>, label: string, key: "certificate" | "encryptWith") => (
    <>
      <Button kind="secondary" icon="upload" onClick={() => ref.current?.click()}>{label}</Button>
      <input ref={ref} type="file" accept=".pem,.crt,.cer,.der" className="sr-only" tabIndex={-1} aria-label={label}
        onChange={async (e) => { const file = e.target.files?.[0]; e.target.value = ""; if (file) change(key, await certificateOf(file)); }} />
    </>
  );
  const stored = (key: "certificate" | "encryptWith", details: ConnectedApp["signing"]) => (form[key] !== start[key]
    ? form[key] && <p className="mt-8 text-small">{t("capp.certificateNew")}</p>
    : details && (
      <div className="mt-8 rounded-lg bg-subtle p-12 text-small">
        <bdi dir="ltr" className="block break-all font-medium">{details.subject}</bdi>
        <span className="text-muted">{t("capp.validUntil", { date: format.date(details.notAfter) })}</span>
        <bdi dir="ltr" className="mt-2 block break-all text-caption text-muted">SHA-256 {details.fingerprint}</bdi>
      </div>
    ));

  const title = saved?.name ?? t("capp.new");
  const days = saved?.signing ? Math.floor((new Date(saved.signing.notAfter).getTime() - Date.now()) / DAY) : null;
  const whoValue = form.who === "group" ? form.groupId ?? "" : form.who;
  const sharing: [keyof ConnectedAppInput & `share${string}`, string | undefined][] = [["shareProfile", undefined], ["shareDepartment", t("capp.shareDepartmentHint")], ["shareGroups", undefined], ["sharePhone", t("capp.sharePhoneHint")]];
  return (
    <>
      <title>{`${title} · Riwaq Admin`}</title>
      <form noValidate onSubmit={(e) => { e.preventDefault(); void save(); }}>
        <Header>
          <PageTitle title={title} parent={{ to: "/sign-in/apps", label: t("capp.title") }} badge={saved && <Badge tone={saved.status === "active" ? "ok" : "neutral"}>{t(`capp.status.${saved.status}`)}</Badge>} />
        </Header>
        {editable && (
          <div className="mb-18 flex flex-wrap justify-end gap-8">
            {saved && <Button kind="ghost" onClick={() => setDialog("disconnect")}>{t("capp.disconnect")}</Button>}
            <Button type="submit" loading={busy} disabled={!!saved && !dirty}>{t(saved ? "shell.save" : "capp.connect")}</Button>
          </div>
        )}
        {!editable && <ReadOnlyNote />}
        <div className="flex flex-col gap-16">
          {failure}
          {secret && (
            <Alert tone="warn" title={t("capp.secretOnce")}>
              <div className="mt-8 flex items-center gap-8">
                <TextInput ltr readOnly value={secret} aria-label={t("capp.secret")} onFocus={(e) => e.target.select()} />
                <IconButton kind="outline" icon="copy" label={t("idp.copy", { what: t("capp.secret") })} onClick={() => void copy(secret)} />
              </div>
            </Alert>
          )}
          {days !== null && days < 30 && <Alert tone={days < 0 ? "bad" : "warn"} title={days < 0 ? t("capp.expired") : t("capp.expiresIn", { count: days })}>{t("capp.signatureHint")}</Alert>}
          <div className="grid items-start gap-16 lg:grid-cols-[1fr_400px]">
            <div className="flex min-w-0 flex-col gap-16">
              <Card title={t(saml ? "capp.fromApp" : "capp.connection")} action={
                <Segmented label={t("capp.protocol")} value={form.kind} options={(["oidc", "oauth", "saml"] as const).filter((k) => !saved || (k === "saml") === (saved.kind === "saml")).map((k) => ({ value: k, label: t(`capp.kindShort.${k}`) }))}
                  onChange={(kind) => { if (editable) change("kind", kind); }} />}>
                <div className="flex flex-col gap-16">
                  {saved && <p className="text-caption text-muted">{t("capp.kindFixed")}</p>}
                  {fieldError("kind") && <p role="alert" className="text-caption text-bad">{fieldError("kind")}</p>}
                  <Field label={t("capp.name")} error={fieldError("name")} hint={t("capp.nameHint")}><TextInput {...text("name")} /></Field>
                  {saml ? (
                    <>
                      {editable && (
                        <div className="rounded-lg bg-subtle p-16">
                          {reading.failure && <div className="mb-12">{reading.failure}</div>}
                          <Button kind="secondary" icon="upload" loading={reading.busy} onClick={() => metadata.current?.click()}>{t("capp.importMetadata")}</Button>
                          <input ref={metadata} type="file" accept=".xml,text/xml,application/xml" className="sr-only" tabIndex={-1} aria-label={t("capp.importMetadata")}
                            onChange={async (e) => { const file = e.target.files?.[0]; e.target.value = ""; if (file) await read(await file.text()); }} />
                        </div>
                      )}
                      <Field label={t("capp.entityId")} error={fieldError("entityId")}><TextInput ltr {...text("entityId")} autoComplete="off" /></Field>
                      <Field label={t("capp.replyUrl")} error={fieldError("replyUrl")}><TextInput ltr {...text("replyUrl")} autoComplete="off" /></Field>
                      <Field label={t("capp.signOutUrl")} error={fieldError("signOutUrl")}><TextInput ltr {...text("signOutUrl")} autoComplete="off" /></Field>
                      <Field label={t("capp.nameId")} error={fieldError("nameId")}>
                        <Select value={form.nameId} disabled={!editable} onChange={(e) => change("nameId", e.target.value === "persistent" ? "persistent" : "email")} options={[{ value: "email", label: t("capp.nameIdEmail") }, { value: "persistent", label: t("capp.nameIdOwn") }]} />
                      </Field>
                      <div>
                        <h3 className="text-small font-medium">{t("capp.signature")}</h3>
                        <p className="mt-2 text-small text-muted">{t("capp.signatureHint")}</p>
                        {form.certificate ? stored("certificate", saved?.signing ?? null) : <p className="mt-8 text-small text-muted">{t("capp.signatureNone")}</p>}
                        {fieldError("certificate") && <p role="alert" className="mt-8 text-caption text-bad">{fieldError("certificate")}</p>}
                        {editable && (
                          <div className="mt-12 flex flex-wrap gap-8">
                            {upload(signing, t("capp.uploadCertificate"), "certificate")}
                            {form.certificate && <Button kind="ghost" onClick={() => change("certificate", "")}>{t("capp.removeCertificate")}</Button>}
                          </div>
                        )}
                      </div>
                      <div>
                        <SettingRow title={t("capp.encrypt")} hint={t("capp.encryptHint")}><Switch label={t("capp.encrypt")} checked={form.encrypt} disabled={!editable} onChange={(v) => change("encrypt", v)} /></SettingRow>
                        {form.encrypt && (
                          <>
                            {form.encryptWith && stored("encryptWith", saved?.encryption ?? null)}
                            {fieldError("encryptWith") && <p role="alert" className="mt-8 text-caption text-bad">{fieldError("encryptWith")}</p>}
                            {editable && <div className="mt-12">{upload(encryption, t("capp.uploadEncryption"), "encryptWith")}</div>}
                          </>
                        )}
                      </div>
                    </>
                  ) : (
                    <>
                      <Field label={t("capp.clientId")} hint={saved ? undefined : t("capp.clientIdNew")}>
                        <div className="flex items-center gap-8">
                          <TextInput ltr readOnly value={saved?.clientId ?? ""} className="bg-subtle" onFocus={(e) => e.target.select()} />
                          {saved && <IconButton kind="outline" icon="copy" label={t("idp.copy", { what: t("capp.clientId") })} onClick={() => void copy(saved.clientId)} />}
                        </div>
                      </Field>
                      <SettingRow title={t("capp.public")} hint={t("capp.publicHint")}><Switch label={t("capp.public")} checked={form.public} disabled={!editable} onChange={(v) => change("public", v)} /></SettingRow>
                      {saved && !saved.public && saved.secretAt && (
                        <div>
                          <p className="text-small text-muted">{t("capp.secretHidden", { date: format.date(saved.secretAt) })}</p>
                          {editable && <div className="mt-8"><Button kind="secondary" icon="refresh-cw" onClick={() => setDialog("replace")}>{t("capp.replaceSecret")}</Button></div>}
                        </div>
                      )}
                      <Field label={t("capp.redirectUrls")} error={fieldError("redirectUrls")} hint={t("capp.redirectHint")}>
                        <TextArea dir="ltr" rows={3} value={redirects} disabled={!editable} spellCheck={false} onChange={(e) => { touch("redirectUrls"); setRedirects(e.target.value); }} placeholder="https://app.example.com/callback" />
                      </Field>
                      <Field label={t("capp.signOutUrl")} error={fieldError("signOutUrl")} hint={t("capp.signOutHint")}><TextInput ltr {...text("signOutUrl")} autoComplete="off" /></Field>
                      <div className="grid gap-16 md:grid-cols-2">
                        <Field label={t("capp.tokenMinutes")} error={fieldError("tokenMinutes")}>
                          <Select value={String(form.tokenMinutes)} disabled={!editable} onChange={(e) => change("tokenMinutes", Number(e.target.value))} options={TOKEN.map((n) => ({ value: String(n), label: n ? names.duration(n) : t("capp.asPolicy") }))} />
                        </Field>
                        <Field label={t("capp.keepMinutes")} error={fieldError("keepMinutes")} hint={t("capp.keepHint")}>
                          <Select value={String(form.keepMinutes)} disabled={!editable} onChange={(e) => change("keepMinutes", Number(e.target.value))} options={KEEP.map((n) => ({ value: String(n), label: n ? names.duration(n) : t("capp.asSession") }))} />
                        </Field>
                      </div>
                    </>
                  )}
                </div>
              </Card>
              <Card title={t("capp.giveApp")}>
                {saved ? (
                  <div className="flex flex-col gap-16">
                    {give(t("capp.discovery"), saved.kind === "oidc" ? saved.give.discovery : undefined)}
                    {give(t("capp.issuer"), saved.give.issuer)}
                    {give(t("capp.authUrl"), saved.give.authUrl)}
                    {give(t("capp.tokenUrl"), saved.give.tokenUrl)}
                    {give(t("capp.userInfoUrl"), saved.give.userInfoUrl)}
                    {give(t("capp.keysUrl"), saved.give.keysUrl)}
                    {give(t("capp.ourEntityId"), saved.give.entityId)}
                    {give(t("capp.signInUrl"), saved.give.signInUrl)}
                    {give(saved.kind === "saml" ? t("capp.sloUrl") : t("capp.endSessionUrl"), saved.give.signOutUrl)}
                    {give(t("capp.metadataUrl"), saved.give.metadataUrl)}
                    {saved.give.certificate && (
                      <div><a className="inline-flex h-38 items-center gap-8 rounded-pill bg-surface px-16 text-small font-medium ring-1 ring-line-2 ring-inset hover:bg-subtle" download="riwaq-signing.pem" href={`data:application/x-pem-file;charset=utf-8,${encodeURIComponent(saved.give.certificate)}`}>{t("capp.downloadCertificate")}</a></div>
                    )}
                    <div>
                      <h3 className="text-small font-medium">{t("capp.sent")}</h3>
                      <ul className="mt-8 flex flex-wrap gap-6">{saved.give.sent.map((s) => <li key={s} className="rounded-pill bg-subtle px-10 py-4 text-caption"><bdi dir="ltr">{s}</bdi></li>)}</ul>
                    </div>
                  </div>
                ) : <p className="text-small text-muted">{t("capp.giveAfterSave")}</p>}
              </Card>
            </div>
            <div className="flex min-w-0 flex-col gap-16">
              <Card title={t("capp.shared")}>
                {sharing.map(([key, hint]) => (
                  <SettingRow key={key} title={t(`capp.${key}`)} hint={hint}><Switch label={t(`capp.${key}`)} checked={form[key] as boolean} disabled={!editable} onChange={(v) => change(key, v as never)} /></SettingRow>
                ))}
                <p className="mt-12 text-small text-muted">{t("capp.roleNote")}</p>
              </Card>
              <Card title={t("capp.rules")}>
                <div className="flex flex-col gap-16">
                  <Field label={t("capp.whoTitle")} error={fieldError("groupId") ?? fieldError("who")} hint={t("capp.whoHint")}>
                    <Select value={whoValue} disabled={!editable}
                      onChange={(e) => { const v = e.target.value; touch("groupId"); setForm((f) => (v === "everyone" || v === "no_one" ? { ...f, who: v, groupId: null } : { ...f, who: "group", groupId: v })); }}
                      options={[{ value: "everyone", label: t("capp.who.everyone") }, ...groups.map((g) => ({ value: g.id, label: g.name })), { value: "no_one", label: t("capp.who.no_one") }]} />
                  </Field>
                  <div>
                    <SettingRow title={t("capp.secondStep")} hint={t("capp.secondStepHint")}><Switch label={t("capp.secondStep")} checked={form.secondStep} disabled={!editable} onChange={(v) => change("secondStep", v)} /></SettingRow>
                    <SettingRow title={t("capp.enabled")} hint={t("capp.enabledHint")}><Switch label={t("capp.enabled")} checked={form.enabled} disabled={!editable} onChange={(v) => change("enabled", v)} /></SettingRow>
                  </div>
                  {narrowed && <Alert tone="warn" title={t("capp.narrowed")} />}
                </div>
              </Card>
            </div>
          </div>
        </div>
      </form>
      {dialog === "replace" && saved && <Replace app={saved} onClose={() => setDialog("")} onDone={setSecret} />}
      {dialog === "disconnect" && saved && <Disconnect app={saved} onClose={() => setDialog("")} />}
    </>
  );
}

function Replace({ app, onClose, onDone }: { app: ConnectedApp; onClose: () => void; onDone: (secret: string) => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const submit = async () => {
    if (await run(async () => { onDone((await api.post<ConnectedApp>(`/connected-apps/${app.id}/secret`)).secret ?? ""); }, t("capp.replaced"))) onClose();
  };
  return (
    <Dialog icon="refresh-cw" tone="bad" title={t("capp.replaceTitle", { name: app.name })} description={t("capp.replaceWarning")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("capp.replaceSecret")}</Button></>}>
      {failure}
    </Dialog>
  );
}

function Disconnect({ app, onClose }: { app: ConnectedApp; onClose: () => void }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  // Leave before the data reloads: the page of an app that is gone would show "not found".
  const submit = async () => { await run(async () => { await api.delete(`/connected-apps/${app.id}`); await navigate("/sign-in/apps"); }, t("capp.disconnected")); };
  return (
    <Dialog icon="plug" tone="bad" title={t("capp.disconnectTitle", { name: app.name })} description={t("capp.disconnectWarning")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("capp.disconnect")}</Button></>}>
      {failure}
    </Dialog>
  );
}
