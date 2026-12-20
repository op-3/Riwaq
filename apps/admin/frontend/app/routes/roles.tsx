import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { AvatarStack, ButtonLink, IconTile, PageTitle, Table, TwoLine, type IconName } from "@riwaq/ui";
import { Header } from "../components/header";
import { PeopleTabs, useNames } from "../components/people-parts";
import { api, type Assignment, type Role } from "../lib/api";
import { useCan } from "../lib/me";
import type { Route } from "./+types/roles";

const ICON: Record<string, IconName> = { super_admin: "shield", user_admin: "users", security_admin: "shield-alert", auditor: "scroll-text" };

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const [roles, assignments] = await Promise.all([
    api.get<Page<Role>>("/roles", undefined, request.signal),
    api.get<Page<Assignment>>("/role-assignments", undefined, request.signal),
  ]);
  return { roles: roles.items, assignments: assignments.items };
}

export default function Roles({ loaderData: { roles, assignments } }: Route.ComponentProps) {
  const { t } = useI18n();
  const can = useCan();
  const names = useNames();
  const table = (title: string, rows: Role[]) => (
    <section className="mb-24">
      <h2 className="mb-14 text-card">{title}</h2>
      <Table label={title} rows={rows} rowKey={(r) => r.id} empty={<p className="p-32 text-center text-small text-muted">{t("rolesPage.noCustom")}</p>}
        columns={[
          { key: "role", header: t("people.role"), cell: (r) => <TwoLine lead={<IconTile icon={(r.key && ICON[r.key]) || "key-round"} size={34} />} title={names.role(r)} /> },
          { key: "covers", header: t("rolesPage.covers"), secondary: true, cell: (r) => <span className="text-muted">{r.key ? t(`roleHints.${r.key}`) : t("rolesPage.customHint")}</span> },
          { key: "people", header: t("rolesPage.holders"), secondary: true, cell: (r) => {
            const holders = assignments.filter((a) => a.roleId === r.id);
            return holders.length ? <span className="flex items-center gap-8"><AvatarStack people={holders.map((h) => ({ name: h.holder }))} /><span className="sr-only">{holders.map((h) => h.holder).join(", ")}</span></span> : <span className="text-muted">{t("people.noDepartment")}</span>;
          } },
          { key: "open", header: <span className="sr-only">{t("rolesPage.view")}</span>, className: "w-100", cell: (r) => <ButtonLink kind="ghost" to={`/roles/${r.id}`}>{t(r.key || !can("roles", "change") ? "rolesPage.view" : "people.edit")}<span className="sr-only">{names.role(r)}</span></ButtonLink> },
        ]} />
    </section>
  );
  return (
    <>
      <title>{`${t("rolesPage.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("people.title")} /></Header>
      <PeopleTabs actions={can("roles", "create") && <ButtonLink icon="plus" to="/roles/new">{t("rolesPage.new")}</ButtonLink>} />
      {table(t("rolesPage.system"), roles.filter((r) => r.key))}
      {table(t("rolesPage.custom"), roles.filter((r) => !r.key))}
    </>
  );
}
