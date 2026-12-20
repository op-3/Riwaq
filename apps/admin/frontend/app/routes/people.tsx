import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useEffect, useState } from "react";
import { Link, useNavigation, useSearchParams } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import {
  Avatar, Badge, Button, ButtonLink, FilterSelect, IconButton, Menu, PageTitle, Pagination, SelectionToolbar, StateMessage, Table, TwoLine, type MenuItem,
} from "@riwaq/ui";
import { Header } from "../components/header";
import { PeopleTabs, Search } from "../components/people-parts";
import { InvitePeople, InvitePerson } from "../components/invite";
import { BulkGroup, BulkSuspend, type BulkResult } from "../components/people-bulk";
import { DeletePerson, PersonForm, STATUS_TONE, SuspendPerson } from "../components/person-forms";
import { api, type Department, type PersonRow, type Role } from "../lib/api";
import { fullName } from "../lib/full-name";
import { useCan, useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/people";

const PAGE_SIZE = 25;

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const q = new URL(request.url).searchParams;
  const page = Math.max(1, Number(q.get("page")) || 1);
  const [people, departments, roles] = await Promise.all([
    api.get<Page<PersonRow>>("/people", { page, pageSize: PAGE_SIZE, search: q.get("search"), departmentId: q.get("departmentId"), roleId: q.get("roleId"), status: q.get("status") }, request.signal),
    api.get<Page<Department>>("/departments", undefined, request.signal),
    // Someone may manage people without seeing roles. Then there is no role filter.
    api.get<Page<Role>>("/roles", undefined, request.signal).catch(() => ({ items: [] as Role[], total: 0 })),
  ]);
  return { page, people, departments: departments.items, roles: roles.items };
}

type Open = { kind: "add" | "invitePeople" | "bulkSuspend" | "bulkGroup" } | { kind: "invite" | "edit" | "suspend" | "delete"; person: PersonRow } | null;

export default function People({ loaderData }: Route.ComponentProps) {
  const { page, people, departments, roles } = loaderData;
  const { t, lang, format } = useI18n();
  const can = useCan();
  const me = useMe();
  const loading = useNavigation().state === "loading";
  const { run } = useAction();
  const [params, setParams] = useSearchParams();
  const [open, setOpen] = useState<Open>(null);
  const close = () => setOpen(null);
  // The selection never outlives the rows it was made on: another page or filter starts empty, so nothing unseen is acted on.
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const shown = params.toString();
  useEffect(() => setSelected(new Set()), [shown]);
  const chosen = people.items.filter((p) => selected.has(p.id));
  const closeBulk = () => { setOpen(null); setSelected(new Set()); };
  const reactivateChosen = async () => {
    const said = (r: BulkResult) => [r.done > 0 && t("people.bulk.reactivated", { count: r.done }), r.failed.length > 0 && t("people.bulk.notChanged", { count: r.failed.length })].filter(Boolean).join(lang === "ar" ? "، " : ". ");
    if (await run(() => api.post<BulkResult>("/people/bulk/reactivate", { ids: chosen.map((p) => p.id) }), said)) setSelected(new Set());
  };

  const filter = (key: string, value: string) =>
    setParams((prev) => { const next = new URLSearchParams(prev); if (value) next.set(key, value); else next.delete(key); if (key !== "page") next.delete("page"); return next; }, { replace: key === "search" });
  const filtered = ["search", "departmentId", "roleId", "status"].some((k) => params.has(k));
  const department = (d: { nameEn: string; nameAr: string }) => (lang === "ar" ? d.nameAr : d.nameEn);
  const all = { value: "", label: t("people.all") };
  const roleName = (r: string) => { const key = `roles.${r}`, text = t(key); return text === key ? r : text; };

  const actions = (p: PersonRow): MenuItem[] => {
    const items: MenuItem[] = [];
    if (can("people", "change") && p.status !== "deleted") items.push({ label: t("people.edit"), icon: "pencil", onSelect: () => setOpen({ kind: "edit", person: p }) });
    if (can("people", "change") && p.status === "invited") items.push({ label: t("invite.action"), icon: "send", onSelect: () => setOpen({ kind: "invite", person: p }) });
    if (p.id === me.id) return items; // The server refuses the rest for your own account.
    if (can("people", "change") && (p.status === "active" || p.status === "invited")) items.push({ label: t("people.suspend"), icon: "user-x", onSelect: () => setOpen({ kind: "suspend", person: p }) });
    if (can("people", "change") && p.status === "suspended")
      items.push({ label: t("people.reactivate"), icon: "user-check", onSelect: () => void run(() => api.post(`/people/${p.id}/reactivate`, {}), t("people.reactivated", { name: fullName(p) })) });
    if (can("people", "delete") && p.status === "deleted")
      items.push({ label: t("people.restore"), icon: "rotate-ccw", onSelect: () => void run(() => api.post(`/people/${p.id}/restore`, {}), t("people.restored", { name: fullName(p) })) });
    if (can("people", "delete") && p.status !== "deleted") items.push("separator", { label: t("people.delete"), icon: "trash-2", danger: true, onSelect: () => setOpen({ kind: "delete", person: p }) });
    return items;
  };

  return (
    <>
      <title>{`${t("people.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("people.title")} /></Header>
      <PeopleTabs actions={can("people", "create") && <>
        <ButtonLink kind="secondary" icon="upload" to="/people/import">{t("import.button")}</ButtonLink>
        <Button kind="secondary" icon="send" onClick={() => setOpen({ kind: "invitePeople" })}>{t("invite.button")}</Button>
        <Button icon="user-plus" onClick={() => setOpen({ kind: "add" })}>{t("people.add")}</Button>
      </>} />

      <div className="mb-18 flex flex-wrap gap-8">
        <Search label={t("people.search")} value={params.get("search") ?? ""} onChange={(v) => filter("search", v)} />
        <FilterSelect label={t("people.department")} value={params.get("departmentId") ?? ""} onChange={(v) => filter("departmentId", v)} options={[all, ...departments.map((d) => ({ value: d.id, label: department(d) }))]} />
        {roles.length > 0 && <FilterSelect label={t("people.role")} value={params.get("roleId") ?? ""} onChange={(v) => filter("roleId", v)} options={[all, ...roles.map((r) => ({ value: r.id, label: roleName(r.key ?? r.name) }))]} />}
        <FilterSelect label={t("people.status")} value={params.get("status") ?? ""} onChange={(v) => filter("status", v)}
          options={[all, ...(["active", "invited", "suspended", "deleted"] as const).map((s) => ({ value: s, label: t(`people.statuses.${s}`) }))]} />
      </div>

      {chosen.length > 0 && (
        <SelectionToolbar count={t("people.bulk.selected", { count: chosen.length })} onClear={<>
          {chosen.every((p) => p.status === "suspended")
            ? <Button kind="secondary" icon="user-check" onClick={() => void reactivateChosen()}>{t("people.reactivate")}</Button>
            : <Button kind="secondary" icon="user-x" onClick={() => setOpen({ kind: "bulkSuspend" })}>{t("people.bulk.suspend")}</Button>}
          <IconButton kind="accent" icon="x" label={t("people.bulk.clear")} onClick={() => setSelected(new Set())} />
        </>}>
          {can("groups", "change") && <Button kind="accent" icon="users" onClick={() => setOpen({ kind: "bulkGroup" })}>{t("people.bulk.addToGroup")}</Button>}
        </SelectionToolbar>
      )}
      <Table label={t("people.title")} rows={people.items} rowKey={(p) => p.id} loading={loading}
        selection={can("people", "change") ? { selected, onChange: setSelected, label: (id) => { const p = people.items.find((x) => x.id === id); return t("people.bulk.select", { name: p ? fullName(p) || p.email : "" }); } } : undefined}
        empty={<StateMessage art={noResults} title={t("people.none")} actions={filtered && <Button onClick={() => setParams({})}>{t("people.clear")}</Button>}>{t("people.noneHint")}</StateMessage>}
        columns={[
          { key: "name", header: t("people.name"), className: "max-md:w-full max-md:max-w-0", cell: (p) => <TwoLine title={<Link to={`/people/${p.id}`} className="hover:underline">{fullName(p)}</Link>} sub={p.email} lead={<Avatar name={fullName(p)} size={34} />} /> },
          { key: "department", header: t("people.department"), secondary: true, cell: (p) => (lang === "ar" ? p.departmentAr : p.departmentEn) ?? <span className="text-muted">{t("people.noDepartment")}</span> },
          { key: "role", header: t("people.role"), secondary: true, cell: (p) => (p.roles.length ? p.roles.map(roleName).join(lang === "ar" ? "، " : ", ") : t("people.member")) },
          { key: "status", header: t("people.status"), cell: (p) => <Badge tone={STATUS_TONE[p.status]}>{t(`people.statuses.${p.status}`)}</Badge> },
          { key: "last", header: t("people.lastSignIn"), secondary: true, cell: (p) => <span className="text-muted">{p.lastSignInAt ? format.when(new Date(p.lastSignInAt)) : t("people.never")}</span> },
          { key: "actions", header: <span className="sr-only">{t("people.actions", { name: "" })}</span>, className: "w-52", cell: (p) => { const items = actions(p); return items.length > 0 && <Menu label={t("people.actions", { name: fullName(p) })} items={items} />; } },
        ]} />
      <Pagination page={page} pageSize={PAGE_SIZE} total={people.total} summary={(from, to) => t("people.range", { from, to, total: people.total })} onPage={(p) => filter("page", String(p))} />

      {(open?.kind === "add" || open?.kind === "edit") && <PersonForm person={open.kind === "edit" ? open.person : undefined} departments={departments} onClose={close} />}
      {open?.kind === "invitePeople" && <InvitePeople departments={departments} onClose={close} />}
      {open?.kind === "invite" && <InvitePerson person={open.person} onClose={close} />}
      {open?.kind === "suspend" && <SuspendPerson person={open.person} onClose={close} />}
      {open?.kind === "bulkSuspend" && <BulkSuspend people={chosen} onClose={closeBulk} />}
      {open?.kind === "bulkGroup" && <BulkGroup people={chosen} onClose={closeBulk} />}
      {open?.kind === "delete" && <DeletePerson person={open.person} onClose={close} />}
    </>
  );
}
