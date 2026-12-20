import { useState } from "react";
import { useNavigate } from "react-router";
import { ApiError, type Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Card, DataList, Dialog, Field, IconButton, PageTitle, PasswordInput, Segmented, Select, SettingRow, Switch, TextInput } from "@riwaq/ui";
import { Header } from "../components/header";
import { DirectoryStatus, ReadOnlyNote, useKeepFresh } from "../components/signin-parts";
import { api, type Directory, type GroupRow } from "../lib/api";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/signin-directory";

export async function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  // Every group that is filled by hand, for the group mappings. Without the right to see groups the list stays empty.
  const groups = async () => {
    const all: GroupRow[] = [];
    try {
      for (let page = 1; page <= 20; page++) {
        const part = await api.get<Page<GroupRow>>("/groups", { kind: "manual", page, pageSize: 100 }, request.signal);
        all.push(...part.items);
        if (all.length >= part.total || part.items.length === 0) break;
      }
    } catch (error) {
      if (!(error instanceof ApiError) || error.status !== 403) throw error;
    }
    return all;
  };
  const [saved, manual] = await Promise.all([params.id === "new" ? null : api.get<Directory>(`/directories/${params.id}`, undefined, request.signal), groups()]);
  return { saved, manual };
}

export default function DirectoryPage({ loaderData, params }: Route.ComponentProps) {
  return <Editor key={params.id} saved={loaderData.saved} manual={loaderData.manual} />;
}

const PORTS = { plain: "389", tls: "636" };
// The fields that Riwaq reads, by the names both kinds of directory use.
const FIELDS = [["mail", "email"], ["givenName, sn", "name"], ["title", "jobTitle"], ["telephoneNumber", "phone"]] as const;

function Editor({ saved, manual }: { saved: Directory | null; manual: GroupRow[] }) {
  const { t, format } = useI18n();
  const navigate = useNavigate();
  const editable = useMe().permissions.signin?.change === "all";
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const sync = useAction();
  const start = {
    name: saved?.name ?? "", kind: saved?.kind ?? "ad", host: saved?.host ?? "", port: String(saved?.port ?? PORTS.tls), tls: saved?.tls ?? true, startTls: saved?.startTls ?? false, baseDn: saved?.baseDn ?? "", bindDn: saved?.bindDn ?? "", filter: saved?.filter ?? "",
    enabled: saved?.enabled ?? true, syncMinutes: String(saved?.syncMinutes ?? 60), suspendMissing: saved?.suspendMissing ?? true, useDepartments: saved?.useDepartments ?? false,
  };
  const [form, setForm] = useState(start);
  const [password, setPassword] = useState<string | null>(null); // null keeps the stored one
  const [groups, setGroups] = useState(saved?.groups ?? []);
  const [test, setTest] = useState<{ ok: boolean; text: string } | "busy" | null>(null);
  const [open, setOpen] = useState<"disconnect" | "missing" | null>(null);
  useKeepFresh(saved?.waiting ?? false);

  const dirty = password !== null || (Object.keys(form) as (keyof typeof form)[]).some((k) => form[k] !== start[k]) || JSON.stringify(groups) !== JSON.stringify(saved?.groups ?? []);
  const mapping = (i: number, part: Partial<Directory["groups"][number]>) => { touch("groups"); setGroups((g) => g.map((m, at) => (at === i ? { ...m, ...part } : m))); };
  // A mapped group stays in the list even when this administrator can't see it.
  const choices = (current: string) => [{ value: "", label: t("providers.chooseGroup"), disabled: true }, ...manual.map((g) => ({ value: g.id, label: g.name })),
    ...(current && !manual.some((g) => g.id === current) ? [{ value: current, label: t("providers.hiddenGroup") }] : [])];
  const change = <K extends keyof typeof form>(key: K, value: (typeof form)[K]) => { touch(key); setTest(null); setForm((f) => ({ ...f, [key]: value })); };
  const text = (key: "name" | "host" | "port" | "baseDn" | "bindDn" | "filter") => ({ value: form[key], disabled: !editable, onChange: (e: { target: { value: string } }) => change(key, e.target.value) });
  const body = () => ({ ...form, port: Number(form.port) || 0, syncMinutes: Number(form.syncMinutes), password, groups: groups.filter((g) => g.dn.trim() || g.groupId) });

  const save = async () => {
    let made: Directory | undefined;
    const ok = await run(async () => { made = saved ? await api.put<Directory>(`/directories/${saved.id}`, body()) : await api.post<Directory>("/directories", body()); }, t(saved ? "people.saved" : "providers.connected"));
    if (!ok) return;
    setPassword(null);
    if (!saved && made) void navigate(`/sign-in/providers/${made.id}`, { replace: true });
  };
  const tryIt = async () => {
    setTest("busy");
    const started = performance.now();
    try {
      await api.post("/directories/test", { ...body(), id: saved?.id ?? null });
      setTest({ ok: true, text: t("providers.works", { seconds: ((performance.now() - started) / 1000).toFixed(1) }) });
    } catch (error) {
      if (error instanceof ApiError && error.problem.fields) { // Shown next to the fields, like after saving.
        setTest(null);
        await run(() => Promise.reject(error), "");
        return;
      }
      const key = error instanceof ApiError ? `error.${error.code}` : "state.offlineHint", found = t(key);
      setTest({ ok: false, text: found === key ? t("state.errorHint") : found });
    }
  };
  const syncNow = (suspendMissing: boolean) => sync.run(() => api.post(`/directories/${saved!.id}/sync`, { suspendMissing }), t("providers.syncStarted"));
  const interval = (v: string) => { const key = `providers.interval.${v}`, found = t(key); return found === key ? t("signIn.minutes", { count: Number(v) }) : found; };

  const title = saved?.name ?? t("providers.newDirectory");
  return (
    <>
      <title>{`${title} · Riwaq Admin`}</title>
      <form noValidate onSubmit={(e) => { e.preventDefault(); void save(); }}>
        <Header>
          <PageTitle title={title} parent={{ to: "/sign-in/providers", label: t("providers.title") }} badge={saved && <DirectoryStatus directory={saved} />} />
        </Header>
        {editable && (
          <div className="mb-18 flex flex-wrap justify-end gap-8">
            {saved && <Button kind="secondary" icon="refresh-cw" loading={sync.busy || saved.waiting} disabled={dirty || !saved.enabled} onClick={() => void syncNow(false)}>{t("providers.syncNow")}</Button>}
            <Button type="submit" loading={busy} disabled={!dirty}>{t(saved ? "shell.save" : "providers.connect")}</Button>
          </div>
        )}
        {!editable && <ReadOnlyNote />}
        <div className="flex max-w-720 flex-col gap-16">
          {failure}
          {saved?.enabled && saved.lastError && <Alert tone="bad" title={t("providers.failing", { name: saved.name })}>{t(`providers.reason.${saved.lastError}`)}</Alert>}
          {saved && saved.missing > 0 && (
            <Alert tone="warn" title={t("providers.missing", { count: saved.missing })} action={editable && saved.suspendMissing && <Button kind="secondary" onClick={() => setOpen("missing")}>{t("providers.suspendThem")}</Button>}>
              {t(saved.suspendMissing ? "providers.missingHint" : "providers.missingKept")}
            </Alert>
          )}
          {saved && (
            <Card title={t("providers.state")}>
              <DataList rows={[
                [t("people.title"), format.number(saved.people)],
                [t("providers.lastSync"), saved.syncedAt ? format.dateTime(saved.syncedAt) : t("providers.never")],
                [t("providers.skipped"), saved.skipped > 0 ? t("providers.skippedCount", { count: saved.skipped }) : t("providers.noneSkipped")],
              ]} />
            </Card>
          )}
          <Card title={t("providers.connection")}>
            <div className="flex flex-col gap-16">
              <fieldset disabled={!editable || !!saved} className="flex flex-col items-start gap-6">
                <legend className="mb-6 text-small text-muted">{t("providers.type")}</legend>
                <Segmented label={t("providers.type")} value={form.kind} onChange={(kind) => change("kind", kind)} options={[{ value: "ad", label: "Active Directory" }, { value: "ldap", label: "LDAP" }]} />
                {saved && <p className="text-caption text-muted">{t("providers.kindFixed")}</p>}
              </fieldset>
              <Field label={t("providers.name")} error={fieldError("name")}><TextInput {...text("name")} /></Field>
              <div className="grid gap-16 md:grid-cols-[1fr_140px]">
                <Field label={t("settings.server")} error={fieldError("host")}><TextInput ltr {...text("host")} autoComplete="off" placeholder="dc01.example.com" /></Field>
                <Field label={t("settings.port")} error={fieldError("port")}><TextInput ltr inputMode="numeric" {...text("port")} /></Field>
              </div>
              <Field label={t("providers.baseDn")} error={fieldError("baseDn")} hint={t("providers.baseDnHint")}><TextInput ltr {...text("baseDn")} autoComplete="off" placeholder="OU=Staff,DC=example,DC=com" /></Field>
              <div className="grid gap-16 md:grid-cols-2">
                <Field label={t("providers.account")} error={fieldError("bindDn")} hint={t("providers.accountHint")}><TextInput ltr {...text("bindDn")} autoComplete="off" /></Field>
                <Field label={t("settings.password")} error={fieldError("password")} hint={saved && password === null ? t("settings.passwordKept") : undefined}>
                  <PasswordInput value={password ?? ""} onChange={(e) => { touch("password"); setTest(null); setPassword(e.target.value || null); }} disabled={!editable} autoComplete="new-password" />
                </Field>
              </div>
              <Field label={t("providers.filter")} error={fieldError("filter")} hint={t("providers.filterHint")}><TextInput ltr {...text("filter")} autoComplete="off" placeholder="(memberOf=CN=Riwaq,OU=Groups,DC=example,DC=com)" /></Field>
              <SettingRow title={t("providers.tls")} hint={form.tls ? t("providers.tlsHint") : <span className="text-warn">{t("providers.tlsOff")}</span>}>
                <Switch label={t("providers.tls")} checked={form.tls} disabled={!editable} onChange={(tls) => {
                  touch("port");
                  setTest(null);
                  // Follow the usual port, unless the administrator typed another one.
                  setForm((f) => ({ ...f, tls, startTls: false, port: Object.values(PORTS).includes(f.port) ? (tls ? PORTS.tls : PORTS.plain) : f.port }));
                }} />
              </SettingRow>
              {form.tls && (
                <fieldset disabled={!editable} className="flex flex-col items-start gap-6">
                  <legend className="mb-6 text-small text-muted">{t("providers.how")}</legend>
                  <Segmented label={t("providers.how")} value={form.startTls ? "starttls" : "ldaps"} options={[{ value: "ldaps", label: "LDAPS" }, { value: "starttls", label: "STARTTLS" }]} onChange={(how) => {
                    touch("port");
                    setTest(null);
                    setForm((f) => ({ ...f, startTls: how === "starttls", port: Object.values(PORTS).includes(f.port) ? (how === "starttls" ? PORTS.plain : PORTS.tls) : f.port }));
                  }} />
                  <p className="text-caption text-muted">{t(form.startTls ? "providers.startTlsHint" : "providers.ldapsHint")}</p>
                </fieldset>
              )}
              {editable && (
                <div className="flex flex-col gap-12">
                  {test && test !== "busy" && <div role="status"><Alert tone={test.ok ? "ok" : "bad"} title={test.text}>{test.ok ? t("providers.worksHint") : undefined}</Alert></div>}
                  <div><Button kind="secondary" icon="plug" loading={test === "busy"} onClick={() => void tryIt()}>{t(test && test !== "busy" ? "providers.testAgain" : "providers.test")}</Button></div>
                </div>
              )}
            </div>
          </Card>
          <Card title={t("providers.matching")}>
            <table className="w-full text-small">
              <thead><tr className="text-caption text-muted"><th scope="col" className="pb-8 text-start font-normal">{t("providers.inDirectory")}</th><th scope="col" className="pb-8 text-start font-normal">{t("providers.inRiwaq")}</th></tr></thead>
              <tbody>
                {FIELDS.map(([from, to]) => <tr key={to} className="border-t border-line"><td className="py-10"><bdi dir="ltr">{from}</bdi></td><td className="py-10">{t(`providers.to.${to}`)}</td></tr>)}
                <tr className="border-t border-line"><td className="py-10"><bdi dir="ltr">{form.kind === "ad" ? "department" : "ou"}</bdi></td><td className="py-10">{t("providers.to.department")}</td></tr>
                <tr className="border-t border-line"><td className="py-10"><bdi dir="ltr">memberOf</bdi></td><td className="py-10">{t("providers.to.groups")}</td></tr>
              </tbody>
            </table>
            <div className="mt-8 border-t border-line pt-16">
              <SettingRow title={t("providers.useDepartments")} hint={t("providers.useDepartmentsHint")}><Switch label={t("providers.useDepartments")} checked={form.useDepartments} disabled={!editable} onChange={(v) => change("useDepartments", v)} /></SettingRow>
            </div>
            <div className="mt-16 border-t border-line pt-16">
              <h3 className="text-small font-medium">{t("providers.groupsTitle")}</h3>
              <p className="mt-2 text-small text-muted">{t("providers.groupsNote")}</p>
              {saved && saved.groupsRefused > 0 && <div className="mt-12"><Alert tone="warn" title={t("providers.groupsRefused", { count: saved.groupsRefused })}>{t("providers.groupsRefusedHint")}</Alert></div>}
              <datalist id="seen-groups">{(saved?.seenGroups ?? []).map((dn) => <option key={dn} value={dn} />)}</datalist>
              <ul className="mt-12 flex flex-col gap-12">
                {groups.map((m, i) => (
                  <li key={i} className="grid items-end gap-8 md:grid-cols-[1fr_220px_auto]">
                    <Field label={t("providers.directoryGroup")}><TextInput ltr list="seen-groups" value={m.dn} disabled={!editable} autoComplete="off" placeholder="CN=Planning,OU=Groups,DC=example,DC=com" onChange={(e) => mapping(i, { dn: e.target.value })} /></Field>
                    <Field label={t("providers.riwaqGroup")}><Select value={m.groupId} disabled={!editable} options={choices(m.groupId)} onChange={(e) => mapping(i, { groupId: e.target.value })} /></Field>
                    {editable && <IconButton kind="ghost" icon="x" label={t("providers.removeMapping")} onClick={() => { touch("groups"); setGroups((g) => g.filter((_, at) => at !== i)); }} />}
                  </li>
                ))}
              </ul>
              {fieldError("groups") && <p role="alert" className="mt-8 text-caption text-bad">{fieldError("groups")}</p>}
              {editable && <div className="mt-12"><Button kind="secondary" icon="plus" disabled={manual.length === 0} onClick={() => setGroups((g) => [...g, { dn: "", groupId: "" }])}>{t("providers.addMapping")}</Button></div>}
              {editable && manual.length === 0 && <p className="mt-8 text-caption text-muted">{t("providers.noManualGroups")}</p>}
            </div>
          </Card>
          <Card title={t("providers.sync")}>
            <SettingRow title={t("providers.every")} hint={fieldError("syncMinutes") ?? t("providers.everyHint")}>
              <fieldset disabled={!editable}><Segmented label={t("providers.every")} value={form.syncMinutes} onChange={(v) => change("syncMinutes", v)} options={[...new Set(["15", "60", "1440", form.syncMinutes])].map((v) => ({ value: v, label: interval(v) }))} /></fieldset>
            </SettingRow>
            <SettingRow title={t("providers.whenLeaves")} hint={t(form.suspendMissing ? "providers.whenLeavesOn" : "providers.whenLeavesOff")}><Switch label={t("providers.whenLeaves")} checked={form.suspendMissing} disabled={!editable} onChange={(v) => change("suspendMissing", v)} /></SettingRow>
            <SettingRow title={t("providers.enabled")} hint={t("providers.enabledHint")}><Switch label={t("providers.enabled")} checked={form.enabled} disabled={!editable} onChange={(v) => change("enabled", v)} /></SettingRow>
          </Card>
          {saved && editable && (
            <Card title={t("providers.disconnect")}>
              <div className="flex flex-wrap items-center justify-between gap-16">
                <p className="max-w-440 text-small text-muted">{t("providers.disconnectHint")}</p>
                <Button kind="danger" onClick={() => setOpen("disconnect")}>{t("providers.disconnect")}</Button>
              </div>
            </Card>
          )}
        </div>
      </form>
      {open === "disconnect" && saved && <Disconnect directory={saved} onClose={() => setOpen(null)} />}
      {open === "missing" && saved && (
        <Dialog icon="user-x" tone="warn" title={t("providers.suspendTitle", { count: saved.missing })} description={t("providers.suspendHint")} onClose={() => setOpen(null)} onSubmit={async () => { if (await syncNow(true)) setOpen(null); }}
          footer={<><Button kind="ghost" onClick={() => setOpen(null)}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={sync.busy}>{t("providers.suspendThem")}</Button></>} />
      )}
    </>
  );
}

function Disconnect({ directory, onClose }: { directory: Directory; onClose: () => void }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  // Leave before the data reloads: the page of a directory that is gone would show "not found".
  const submit = async () => { await run(async () => { await api.delete(`/directories/${directory.id}`); await navigate("/sign-in/providers"); }, t("providers.disconnected")); };
  return (
    <Dialog icon="plug" tone="bad" title={t("providers.disconnectTitle", { name: directory.name })} description={t("providers.disconnectWarning", { count: directory.people })} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("providers.disconnect")}</Button></>}>
      {failure}
    </Dialog>
  );
}
