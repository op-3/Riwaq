import { useState } from "react";
import { useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, ChoiceCard, Dialog, Field, IconTile, PageTitle, Table, TextInput } from "@riwaq/ui";
import { Header } from "../components/header";
import { SettingsTabs } from "../components/settings-parts";
import { api, type AgentConnection, type Operation } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/settings-domains";

type Domains = { layout: "single-domain" | "subdomains"; domains: { part: "admin" | "sso" | "portal" | "drive" | "meet"; url: string }[]; certificate: "public" | "uploaded" | "unknown"; email?: string; agent: AgentConnection };

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  return api.get<Domains>("/settings/domains", undefined, request.signal);
}

const hostOf = (url: string) => { try { return new URL(url).host; } catch { return url; } };

/** Where the installation answers. A change is an Agent operation: everybody signs in again afterwards. */
export default function SettingsDomains({ loaderData: d }: Route.ComponentProps) {
  const { t } = useI18n();
  const change = useCan()("settings", "change");
  const [open, setOpen] = useState(false);
  return (
    <>
      <title>{`${t("domains.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("settings.title")} /></Header>
      <SettingsTabs actions={change && <Button icon="pencil" disabled={d.agent.state !== "connected"} onClick={() => setOpen(true)}>{t("domains.change")}</Button>} />
      {d.agent.state !== "connected" && change && <div className="mb-16"><Alert tone="info" title={t("domains.noAgent")}>{t("domains.noAgentHint")}</Alert></div>}
        <Table label={t("domains.title")} rowKey={(r) => r.part} rows={d.domains} columns={[
          { key: "address", header: t("domains.address"), cell: (r) => <span className="flex items-center gap-12"><IconTile icon="globe" size={38} /><bdi className="font-medium">{hostOf(r.url)}{new URL(r.url).pathname.replace(/\/$/, "")}</bdi></span> },
          { key: "for", header: t("domains.usedFor"), cell: (r) => t(`domains.parts.${r.part}`) },
          { key: "cert", header: t("domains.certificate"), secondary: true, cell: () => t(`domains.${d.certificate}`) },
          { key: "state", header: t("domains.status"), cell: (r) => r.url.startsWith("https://") ? <Badge tone="ok">{t("domains.https")}</Badge> : <Badge tone="warn">{t("domains.noHttps")}</Badge> },
        ]} />
      {d.certificate !== "unknown" && <p className="mt-16 text-small text-muted">{d.certificate === "public" ? t("domains.publicHint", { email: d.email ?? "–" }) : t("domains.uploadedHint")}</p>}
      {open && <Change d={d} onClose={() => setOpen(false)} />}
    </>
  );
}

function Change({ d, onClose }: { d: Domains; onClose: () => void }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  const drive = d.domains.some((x) => x.part === "drive"), meet = d.domains.some((x) => x.part === "meet");
  const [layout, setLayout] = useState(d.layout);
  const [v, setV] = useState({ site: "", adminHost: "", ssoHost: "", portalHost: "", driveHost: "", meetHost: "", email: d.email ?? "" });
  const input = (k: keyof typeof v, label: string, placeholder: string) => (
    <Field label={label}><TextInput ltr required value={v[k]} placeholder={placeholder} onChange={(e) => setV({ ...v, [k]: e.target.value.trim().toLowerCase() })} /></Field>
  );
  const submit = async () => {
    const body = layout === "single-domain" ? { layout, site: v.site, email: v.email } : { layout, adminHost: v.adminHost, ssoHost: v.ssoHost, portalHost: v.portalHost, driveHost: drive ? v.driveHost : "", meetHost: meet ? v.meetHost : "", email: v.email };
    let op: Operation | undefined;
    if (await run(async () => { op = await api.post<Operation>("/settings/domains", { ...body, key: crypto.randomUUID() }); }, t("domains.started")) && op) void navigate(`/monitoring/agent/operations/${op.id}`);
  };
  return (
    <Dialog tone="warn" icon="globe" width={560} title={t("domains.changeTitle")} description={t("domains.changeHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("domains.changeNow")}</Button></>}>
      {failure}
      <div className="grid gap-12 md:grid-cols-2">
        <ChoiceCard name="layout" checked={layout === "single-domain"} onChange={() => setLayout("single-domain")} title={t("domains.single")} hint={t("domains.singleHint")} />
        <ChoiceCard name="layout" checked={layout === "subdomains"} onChange={() => setLayout("subdomains")} title={t("domains.multi")} hint={t("domains.multiHint")} />
      </div>
      {layout === "single-domain" ? input("site", t("domains.site"), "riwaq.example.com") : <>
        {input("portalHost", t("domains.parts.portal"), "portal.example.com")}
        {input("adminHost", t("domains.parts.admin"), "admin.example.com")}
        {input("ssoHost", t("domains.parts.sso"), "id.example.com")}
        {drive && input("driveHost", t("domains.parts.drive"), "drive.example.com")}
        {meet && input("meetHost", t("domains.parts.meet"), "meet.example.com")}
      </>}
      {d.certificate === "public" ? <Field label={t("domains.email")} hint={t("domains.emailHint")}><TextInput ltr type="email" required value={v.email} onChange={(e) => setV({ ...v, email: e.target.value.trim() })} /></Field>
        : <Alert tone="info" title={t("domains.keepsCertificate")}>{t("domains.keepsCertificateHint")}</Alert>}
      <Alert tone="warn" title={t("domains.signOut")}>{t("domains.signOutHint")}</Alert>
      <p className="text-small text-muted">{t("domains.connected")}</p>
    </Dialog>
  );
}
