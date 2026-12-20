import empty from "@riwaq/assets/illustrations/empty-list.svg";
import { useState } from "react";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, ButtonLink, Card, DataList, Dialog, Field, IconTile, PageTitle, Select, StateMessage, Switch, Table, TextInput, TwoLine, useToast } from "@riwaq/ui";
import { Header } from "../components/header";
import { useNames } from "../components/people-parts";
import { SettingsTabs } from "../components/settings-parts";
import { api, type ApiKey, type ApiKeyCreated, type ApiKeys, type Networks, type Role } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/settings-api-keys";

const LIFETIMES = [30, 90, 180, 365] as const;
const DAY = 86_400_000;

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const [state, roles, networks] = await Promise.all([
    api.get<ApiKeys>("/settings/api-keys", undefined, request.signal),
    api.get<Page<Role>>("/roles", undefined, request.signal).catch(() => null), // needs its own permission
    api.get<Networks>("/security/networks", undefined, request.signal).catch(() => null),
  ]);
  return { state, roles: roles?.items ?? null, trusted: networks ? networks.trusted.length : null };
}

export default function ApiKeysPage({ loaderData: { state, roles, trusted } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useNames();
  const change = useCan()("settings", "change");
  const { busy, run } = useAction();
  const [adding, setAdding] = useState(false);
  const [made, setMade] = useState<(ApiKeyCreated & { name: string; role: string }) | null>(null);
  const [revoking, setRevoking] = useState<ApiKey | null>(null);
  const role = (k: { roleKey: string | null; roleName: string }) => names.role({ key: k.roleKey, name: k.roleName });
  const expires = (k: ApiKey) => {
    const left = Math.ceil((new Date(k.expiresAt).getTime() - Date.now()) / DAY);
    if (left <= 0) return <Badge tone="bad">{t("keys.expired")}</Badge>;
    if (left <= 14) return <Badge tone="warn">{t("keys.inDays", { count: left })}</Badge>;
    return <span className="whitespace-nowrap">{format.date(k.expiresAt)}</span>;
  };
  return (
    <>
      <title>{`${t("keys.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("settings.title")} /></Header>
      <SettingsTabs actions={change && <Button icon="plus" onClick={() => setAdding(true)}>{t("keys.create")}</Button>} />
      {state.enabled && trusted === 0 && <div className="mb-16"><Alert tone="warn" title={t("keys.noNetworks")} action={<ButtonLink kind="secondary" to="/security/networks">{t("keys.addNetwork")}</ButtonLink>} /></div>}
      <Card>
        <div className="flex items-center justify-between gap-16">
          <div className="min-w-0">
            <p className="text-card">{t("keys.access")}</p>
            <p className="text-small text-muted"><bdi dir="ltr">{`${location.origin}${import.meta.env.BASE_URL}api/v1`}</bdi> · {t("keys.rules")}</p>
          </div>
          <Switch label={t("keys.access")} checked={state.enabled} disabled={!change || busy}
            onChange={(enabled) => void run(() => api.put("/settings/api-keys/access", { enabled }), t(enabled ? "keys.switchedOn" : "keys.switchedOff"))} />
        </div>
      </Card>
      <div className="mt-16">
        <Table label={t("keys.title")} rows={state.keys} rowKey={(k) => k.id}
          empty={<StateMessage art={empty} title={t("keys.none")}>{t("keys.noneHint")}</StateMessage>}
          columns={[
            { key: "key", header: t("keys.key"), className: "max-md:w-full max-md:max-w-0", cell: (k) => <TwoLine lead={<IconTile icon="key-round" size={38} />} title={<bdi>{k.name}</bdi>} sub={<><bdi dir="ltr">{`rwq_••••${k.tail}`}</bdi><span className="md:hidden"> · {role(k)}</span></>} /> },
            { key: "can", header: t("keys.canDo"), secondary: true, cell: (k) => <>{t("keys.readAs", { role: role(k) })}</> },
            { key: "used", header: t("keys.lastUsed"), secondary: true, cell: (k) => <span className="whitespace-nowrap text-muted">{k.lastUsedAt ? format.ago(k.lastUsedAt) : t("keys.never")}</span> },
            { key: "expires", header: t("keys.expires"), cell: expires },
            { key: "revoke", header: "", cell: (k) => change && (
              <button type="button" onClick={() => setRevoking(k)} className="rounded-sm text-small font-medium hover:underline">
                <span aria-hidden="true">{t("keys.revoke")}</span><span className="sr-only">{t("keys.revokeOne", { name: k.name })}</span>
              </button>) },
          ]} />
      </div>
      <p className="mt-16 text-small text-muted">{t("keys.limits")}</p>
      {adding && <Create roles={roles} role={role} onClose={() => setAdding(false)} onMade={(m) => { setAdding(false); setMade(m); }} />}
      {made && <Made made={made} onClose={() => setMade(null)} />}
      {revoking && <Revoke apiKey={revoking} onClose={() => setRevoking(null)} />}
    </>
  );
}

function Create({ roles, role, onClose, onMade }: { roles: Role[] | null; role: (k: { roleKey: string | null; roleName: string }) => string; onClose: () => void; onMade: (m: ApiKeyCreated & { name: string; role: string }) => void }) {
  const { t } = useI18n();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [name, setName] = useState("");
  const [roleId, setRoleId] = useState("");
  const [days, setDays] = useState("90");
  const submit = async () => {
    let made: ApiKeyCreated | undefined;
    if (await run(async () => { made = await api.post<ApiKeyCreated>("/settings/api-keys", { name, roleId, days: Number(days) }); }, "") && made) {
      const chosen = roles!.find((r) => r.id === roleId)!;
      onMade({ ...made, name: name.trim(), role: role({ roleKey: chosen.key, roleName: chosen.name }) });
    }
  };
  return (
    <Dialog icon="key-round" title={t("keys.create")} description={t("keys.createHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy} disabled={!roles}>{t("keys.create")}</Button></>}>
      {failure}
      {!roles && <Alert tone="warn" title={t("keys.needRoles")} />}
      <Field label={t("keys.name")} hint={t("keys.nameHint")} error={fieldError("name")}>
        <TextInput required maxLength={80} value={name} onChange={(e) => { setName(e.target.value); touch("name"); }} />
      </Field>
      <Field label={t("keys.role")} hint={t("keys.roleHint")} error={fieldError("roleId")}>
        <Select required value={roleId} onChange={(e) => { setRoleId(e.target.value); touch("roleId"); }}
          options={[{ value: "", label: t("keys.chooseRole"), disabled: true }, ...(roles ?? []).map((r) => ({ value: r.id, label: role({ roleKey: r.key, roleName: r.name }) }))]} />
      </Field>
      <Field label={t("keys.expires")} error={fieldError("days")}>
        <Select value={days} onChange={(e) => setDays(e.target.value)} options={LIFETIMES.map((d) => ({ value: String(d), label: t("keys.afterDays", { count: d }) }))} />
      </Field>
    </Dialog>
  );
}

function Made({ made, onClose }: { made: ApiKeyCreated & { name: string; role: string }; onClose: () => void }) {
  const { t, format } = useI18n();
  const toast = useToast();
  const copy = async () => {
    try { await navigator.clipboard.writeText(made.key); toast({ text: t("idp.copied") }); } catch { toast({ tone: "bad", text: t("idp.copyFailed") }); }
  };
  return (
    <Dialog icon="key-round" width={560} title={t("keys.copyNow")} description={t("keys.copyHint")} onClose={onClose}
      footer={<Button onClick={onClose}>{t("keys.copied")}</Button>}>
      <div className="flex items-center gap-12 rounded-md bg-canvas p-8 ps-16">
        <code dir="ltr" aria-label={t("keys.key")} className="min-w-0 flex-1 break-all text-small">{made.key}</code>
        <Button icon="copy" onClick={() => void copy()}>{t("keys.copy")}</Button>
      </div>
      <div className="mt-18"><DataList rows={[[t("keys.name"), made.name], [t("keys.canDo"), t("keys.readAs", { role: made.role })], [t("keys.expires"), format.date(made.expiresAt)]]} /></div>
    </Dialog>
  );
}

function Revoke({ apiKey, onClose }: { apiKey: ApiKey; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const submit = async () => { if (await run(() => api.delete(`/settings/api-keys/${apiKey.id}`), t("keys.revoked", { name: apiKey.name }))) onClose(); };
  return (
    <Dialog icon="key-round" tone="warn" title={t("keys.revokeAsk", { name: apiKey.name })} description={t("keys.revokeHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("keys.revoke")}</Button></>}>
      {failure}
    </Dialog>
  );
}
