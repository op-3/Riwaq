import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Badge, ButtonLink, IconTile, PageTitle, Table, TwoLine } from "@riwaq/ui";
import { Header } from "../components/header";
import { SignInTabs } from "../components/signin-parts";
import { api, type ConnectedApp } from "../lib/api";
import { useMe } from "../lib/me";
import type { Route } from "./+types/signin-apps";

export const clientLoader = async ({ request }: Route.ClientLoaderArgs) => (await api.get<Page<ConnectedApp>>("/connected-apps", undefined, request.signal)).items;

const DAY = 86_400_000;

export default function ConnectedApps({ loaderData: apps }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const editable = useMe().permissions.signin?.change === "all";
  const who = (a: ConnectedApp) => (a.builtIn ? t("capp.administrators") : a.who === "group" ? <bdi>{a.groupName}</bdi> : t(`capp.who.${a.who}`));
  const proof = (a: ConnectedApp) => {
    if (a.builtIn) return <span className="text-muted">{t("capp.managed")}</span>;
    if (a.kind !== "saml") return <span className="text-muted">{a.public || !a.secretAt ? t("capp.noSecret") : t("capp.secretSince", { date: format.date(a.secretAt) })}</span>;
    if (!a.signing) return <span className="text-muted">{t("capp.noCertificate")}</span>;
    const days = Math.floor((new Date(a.signing.notAfter).getTime() - Date.now()) / DAY);
    if (days < 0) return <Badge tone="bad">{t("capp.expired")}</Badge>;
    if (days < 30) return <Badge tone="warn">{t("capp.expiresIn", { count: days })}</Badge>;
    return <span className="text-muted">{t("capp.until", { date: format.date(a.signing.notAfter) })}</span>;
  };
  return (
    <>
      <title>{`${t("capp.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("signIn.title")} /></Header>
      <SignInTabs actions={editable && <ButtonLink to="/sign-in/apps/new" icon="plus">{t("capp.connect")}</ButtonLink>} />
      <Table label={t("capp.title")} rows={apps} rowKey={(a) => a.id + a.clientId}
        columns={[
          { key: "app", header: t("capp.app"), className: "max-md:w-full", cell: (a) => <TwoLine lead={<IconTile icon={a.builtIn ? "layout-grid" : a.kind === "saml" ? "shield" : "app-window"} size={34} />} title={<bdi>{a.name}</bdi>} sub={a.builtIn ? t("capp.builtIn") : <bdi dir="ltr">{a.host}</bdi>} /> },
          { key: "kind", header: t("capp.protocol"), secondary: true, cell: (a) => t(`capp.kind.${a.kind}`) },
          { key: "who", header: t("capp.whoTitle"), secondary: true, cell: who },
          { key: "proof", header: t("capp.proof"), secondary: true, cell: proof },
          { key: "status", header: t("people.status"), cell: (a) => <Badge tone={a.status === "active" ? "ok" : "neutral"}>{t(`capp.status.${a.status}`)}</Badge> },
          { key: "open", header: <span className="sr-only">{t("signIn.open")}</span>, className: "w-100", cell: (a) => !a.builtIn && <ButtonLink kind="ghost" to={`/sign-in/apps/${a.id}`}>{t(editable ? "people.edit" : "signIn.open")}<span className="sr-only">{a.name}</span></ButtonLink> },
        ]} />
      <p className="mt-12 text-small text-muted">{t("capp.listNote")}</p>
    </>
  );
}
