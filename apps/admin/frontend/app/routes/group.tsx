import { useState } from "react";
import { useNavigate, useSearchParams } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Badge, Button, Card, Dialog, Icon, IconTile, PageTitle, Pagination, Segmented, SettingRow, StatTile, Switch, Table, TwoLine } from "@riwaq/ui";
import { GroupForm } from "../components/group-form";
import { Header } from "../components/header";
import { Picker, useNames, type Pick } from "../components/people-parts";
import { api, type Assignment, type Department, type Group, type Member } from "../lib/api";
import { useCan } from "../lib/me";
import { fullName } from "../lib/full-name";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/group";

const PAGE_SIZE = 25;

export async function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  const page = Math.max(1, Number(new URL(request.url).searchParams.get("page")) || 1);
  const [group, members, departments, assignments] = await Promise.all([
    api.get<Group>(`/groups/${params.id}`, undefined, request.signal),
    api.get<Page<Member>>(`/groups/${params.id}/members`, { page, pageSize: PAGE_SIZE }, request.signal),
    api.get<Page<Department>>("/departments", undefined, request.signal).catch(() => ({ items: [] as Department[] })),
    api.get<Page<Assignment>>("/role-assignments", { groupId: params.id }, request.signal).catch(() => null),
  ]);
  return { page, group, members, departments: departments.items, assignments: assignments?.items ?? null };
}

export default function GroupPage({ loaderData }: Route.ComponentProps) {
  const { page, group, members, departments, assignments } = loaderData;
  const { t, format } = useI18n();
  const can = useCan();
  const names = useNames();
  const navigate = useNavigate();
  const { run, busy } = useAction();
  const [, setParams] = useSearchParams();
  const [open, setOpen] = useState<"edit" | "members" | "delete" | null>(null);
  const change = can("groups", "change");
  const { name, description, kind, departmentId, parentId, quotaBytes, canRequestMore } = group;

  return (
    <>
      <title>{`${names.group(group)} · Riwaq Admin`}</title>
      <Header><PageTitle title={names.group(group)} parent={{ to: "/groups", label: t("groups.title") }} /></Header>
      <div className="mb-18 flex flex-wrap items-center justify-between gap-12">
        <p className="text-small text-muted"><bdi>{names.groupAbout(group)}</bdi></p>
        <div className="flex flex-wrap gap-8">
          {can("groups", "delete") && kind !== "everyone" && <Button kind="secondary" icon="trash-2" onClick={() => setOpen("delete")}>{t("groups.delete")}</Button>}
          {change && <Button kind="secondary" icon="pencil" onClick={() => setOpen("edit")}>{t("people.edit")}</Button>}
          {change && kind === "manual" && <Button icon="user-plus" onClick={() => setOpen("members")}>{t("groups.addMembers")}</Button>}
        </div>
      </div>

      <div className="mb-16 grid gap-16 md:grid-cols-3">
        <StatTile label={t("groups.members")} value={format.number(members.total)} note={t(`groups.kinds.${kind}`)} />
        <StatTile label={t("groups.quota")} value={quotaBytes ? format.bytes(quotaBytes) : t("groups.noQuota")} />
        <StatTile label={t("rolesPage.title")} value={assignments ? format.number(assignments.length) : "–"} note={assignments ? undefined : t("groups.rolesHidden")} />
      </div>

      <div className="grid items-start gap-16 lg:grid-cols-[1fr_320px]">
        <div className="min-w-0">
          <Table label={t("groups.members")} rows={members.items} rowKey={(m) => m.id} empty={<p className="p-32 text-center text-small text-muted">{t("groups.empty")}</p>}
            columns={[
              { key: "name", header: t("groups.member"), className: "max-md:w-full max-md:max-w-0", cell: (m) => <TwoLine title={fullName(m)} sub={m.email} lead={<Avatar name={fullName(m)} size={34} />} /> },
              { key: "job", header: t("people.jobTitle"), secondary: true, cell: (m) => <bdi>{m.jobTitle}</bdi> },
              { key: "role", header: t("groups.roleInGroup"), cell: (m) => (m.role ? <Badge tone={m.role === "manager" ? "dark" : "neutral"}>{t(`groups.memberRoles.${m.role}`)}</Badge> : <span className="text-caption text-muted">{t("groups.viaRule")}</span>) },
              { key: "remove", header: <span className="sr-only">{t("groups.remove")}</span>, cell: (m) => change && kind === "manual" && m.role === "member" && (
                <Button kind="ghost" disabled={busy} className="max-md:px-8" aria-label={t("groups.removeName", { name: fullName(m) })}
                  onClick={() => void run(() => api.delete(`/groups/${group.id}/members/${m.id}`), t("groups.removed", { name: fullName(m) }))}><span className="max-md:hidden">{t("groups.remove")}</span><Icon name="x" size={16} className="md:hidden" /></Button>) },
            ]} />
          <Pagination page={page} pageSize={PAGE_SIZE} total={members.total} summary={(from, to) => t("people.range", { from, to, total: members.total })} onPage={(p) => setParams({ page: String(p) })} />
        </div>
        <div className="flex flex-col gap-16">
          {assignments && (
            <Card title={t("groups.canDo")}>
              {assignments.length === 0
                ? <p className="text-small text-muted">{t("groups.noRoles")}</p>
                : <ul className="flex flex-col gap-12">{assignments.map((a) => {
                  const d = departments.find((x) => x.id === a.departmentId);
                  return <li key={a.id}><TwoLine lead={<IconTile icon="shield" size={34} />} title={names.role({ key: a.roleKey, name: a.roleName })} sub={a.departmentId ? (d ? names.department(d) : t("scope.one")) : t("scope.all")} /></li>;
                })}</ul>}
            </Card>
          )}
          <Card title={t("groups.storage")}>
            <SettingRow title={t("groups.quota")}><span className="text-small">{quotaBytes ? format.bytes(quotaBytes) : t("groups.noQuota")}</span></SettingRow>
            <SettingRow title={t("groups.requestMore")}>
              <Switch label={t("groups.requestMore")} checked={canRequestMore} disabled={!change || busy}
                onChange={(on) => void run(() => api.put(`/groups/${group.id}`, { name, description, kind, departmentId, parentId, quotaBytes, canRequestMore: on }), t("people.saved"))} />
            </SettingRow>
          </Card>
        </div>
      </div>

      {open === "edit" && <GroupForm group={group} departments={departments} onClose={() => setOpen(null)} />}
      {open === "members" && <AddMembers group={group} onClose={() => setOpen(null)} />}
      {open === "delete" && <DeleteGroup group={group} onClose={() => setOpen(null)} onDeleted={() => void navigate("/groups")} />}
    </>
  );
}

function AddMembers({ group, onClose }: { group: Group; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, fieldError, failure } = useAction("inline");
  const [picked, setPicked] = useState<Pick[]>([]);
  const [role, setRole] = useState<"member" | "manager">("member");
  const submit = async () => {
    if (picked.length && await run(() => api.post(`/groups/${group.id}/members`, { users: picked.map((p) => p.id), role }), t("groups.membersAdded", { count: picked.length }))) onClose();
  };
  return (
    <Dialog title={t("groups.addMembers")} width={520} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy} disabled={picked.length === 0}>{t("groups.addMembers")}</Button></>}>
      {failure}
      {fieldError("users") && <p role="alert" className="text-small text-bad">{fieldError("users")}</p>}
      <div><Segmented label={t("groups.roleInGroup")} value={role} onChange={setRole} options={(["member", "manager"] as const).map((r) => ({ value: r, label: t(`groups.memberRoles.${r}`) }))} /></div>
      <Picker multiple picked={picked} onChange={setPicked} />
    </Dialog>
  );
}

function DeleteGroup({ group, onClose, onDeleted }: { group: Group; onClose: () => void; onDeleted: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  // The page must not reload a group that is gone, so it leaves first.
  const submit = async () => { if (await run(async () => { await api.delete(`/groups/${group.id}`); onDeleted(); }, t("groups.deleted", { name: group.name }))) onClose(); };
  return (
    <Dialog icon="trash-2" tone="bad" title={t("groups.deleteTitle", { name: group.name })} description={t("groups.deleteHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("groups.delete")}</Button></>}>{failure}</Dialog>
  );
}
