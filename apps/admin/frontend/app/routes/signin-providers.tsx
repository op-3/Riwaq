import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import type { ReactNode } from "react";
import { useNavigate } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, ButtonLink, Icon, IconTile, Menu, PageTitle, StateMessage, Table, TwoLine, type IconName } from "@riwaq/ui";
import { Header } from "../components/header";
import { DirectoryStatus, ProviderStatus, SignInTabs, useKeepFresh } from "../components/signin-parts";
import { api, type Directory, type Provider } from "../lib/api";
import { useMe } from "../lib/me";
import type { Route } from "./+types/signin-providers";

export const clientLoader = async ({ request }: Route.ClientLoaderArgs) => {
  const [directories, providers] = await Promise.all([api.get<Page<Directory>>("/directories", undefined, request.signal), api.get<Page<Provider>>("/providers", undefined, request.signal)]);
  return { directories: directories.items, providers: providers.items };
};

type Row = { id: string; name: string; host: string; icon: IconName; kind: string; people: number | null; last: ReactNode; status: ReactNode; to: string };

export default function Providers({ loaderData: { directories, providers } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const navigate = useNavigate();
  const editable = useMe().permissions.signin?.change === "all";
  useKeepFresh(directories.some((d) => d.waiting));
  const never = <span className="text-muted">{t("providers.never")}</span>;
  const rows: Row[] = [
    ...directories.map((d): Row => ({ id: d.id, name: d.name, host: d.host, icon: "network", kind: t(`providers.kind.${d.kind}`), people: d.people, status: <DirectoryStatus directory={d} />, to: `/sign-in/providers/${d.id}`,
      last: d.syncedAt ? <span className="text-muted">{format.dateTime(d.syncedAt)}</span> : never })),
    ...providers.map((p): Row => ({ id: p.id, name: p.name, host: p.host, icon: p.kind === "saml" ? "shield" : "globe", kind: t(`providers.kind.${p.kind}`), people: p.people, status: <ProviderStatus provider={p} />, to: `/sign-in/providers/external/${p.id}`,
      last: p.lastOkAt ? <span className="text-muted">{t("idp.lastSignIn", { date: format.dateTime(p.lastOkAt) })}</span> : never })),
  ];
  const failing = directories.filter((d) => d.enabled && d.lastError);
  const add = editable && (
    <Menu label={t("idp.addProvider")} triggerClassName="inline-flex h-38 shrink-0 items-center justify-center gap-8 rounded-pill bg-ink px-16 text-small font-medium whitespace-nowrap text-on-dark transition-colors hover:bg-ink-2"
      trigger={<><Icon name="plus" size={16} />{t("idp.addProvider")}</>}
      items={[
        { label: t("idp.choose.directory"), icon: "network", onSelect: () => void navigate("/sign-in/providers/new") },
        { label: t("idp.choose.oidc"), icon: "globe", onSelect: () => void navigate("/sign-in/providers/external/new?kind=oidc") },
        { label: t("idp.choose.saml"), icon: "shield", onSelect: () => void navigate("/sign-in/providers/external/new?kind=saml") },
      ]} />
  );
  return (
    <>
      <title>{`${t("providers.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("signIn.title")} /></Header>
      <SignInTabs actions={add} />
      {rows.length === 0 ? (
        <StateMessage art={emptyList} title={t("idp.none")}>{t("idp.noneHint")}</StateMessage>
      ) : (
        <Table label={t("providers.title")} rows={rows} rowKey={(r) => r.id}
          columns={[
            { key: "name", header: t("providers.provider"), className: "max-md:w-full", cell: (r) => <TwoLine lead={<IconTile icon={r.icon} size={34} />} title={<bdi>{r.name}</bdi>} sub={<bdi dir="ltr">{r.host}</bdi>} /> },
            { key: "kind", header: t("providers.type"), secondary: true, cell: (r) => r.kind },
            { key: "people", header: t("people.title"), secondary: true, cell: (r) => (r.people === null ? <span className="text-muted">{t("idp.unknown")}</span> : format.number(r.people)) },
            { key: "last", header: t("idp.lastUse"), secondary: true, cell: (r) => r.last },
            { key: "status", header: t("people.status"), cell: (r) => r.status },
            { key: "open", header: <span className="sr-only">{t("signIn.open")}</span>, className: "w-100", cell: (r) => <ButtonLink kind="ghost" to={r.to}>{t(editable ? "people.edit" : "signIn.open")}<span className="sr-only">{r.name}</span></ButtonLink> },
          ]} />
      )}
      {failing.map((d) => (
        <div key={d.id} className="mt-16">
          <Alert tone="bad" title={t("providers.failing", { name: d.name })} action={<ButtonLink kind="secondary" to={`/sign-in/providers/${d.id}`}>{t("signIn.open")}</ButtonLink>}>{t(`providers.reason.${d.lastError}`)}</Alert>
        </div>
      ))}
      {providers.filter((p) => p.status === "failing").map((p) => (
        <div key={p.id} className="mt-16">
          <Alert tone="bad" title={t("idp.failing", { name: p.name })} action={<ButtonLink kind="secondary" to={`/sign-in/providers/external/${p.id}`}>{t("signIn.open")}</ButtonLink>}>
            {t(p.lastError === "invalid_signature" ? "idp.reason.invalid_signature" : "idp.reason.other", { code: p.lastError })}
          </Alert>
        </div>
      ))}
    </>
  );
}
