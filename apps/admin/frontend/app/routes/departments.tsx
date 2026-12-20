import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useState } from "react";
import { useSearchParams } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, FilterSelect, IconTile, Menu, Pagination, StateMessage, Table, TwoLine } from "@riwaq/ui";
import { DeleteDepartment, DepartmentForm, OrganizationHeader } from "../components/organization-parts";
import { Search, useNames } from "../components/people-parts";
import { api, type Department, type Organization } from "../lib/api";
import { departmentTree, flatten, fold } from "../lib/departments";
import { useCan } from "../lib/me";
import type { Route } from "./+types/departments";

const PAGE_SIZE = 25;

export async function clientLoader({ request: { signal } }: Route.ClientLoaderArgs) {
  const [organization, departments] = await Promise.all([api.get<Organization>("/organization", undefined, signal), api.get<Page<Department>>("/departments", undefined, signal)]);
  return { organization, departments: departments.items };
}

// Search, level and page work on the list that is already here.
export const shouldRevalidate = ({ currentUrl, nextUrl }: { currentUrl: URL; nextUrl: URL }) => currentUrl.href === nextUrl.href || currentUrl.pathname !== nextUrl.pathname;

export default function Departments({ loaderData: { organization, departments } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const can = useCan();
  const names = useNames();
  const [params, setParams] = useSearchParams();
  const [open, setOpen] = useState<{ kind: "add" } | { kind: "edit" | "delete"; department: Department } | null>(null);
  const filter = (key: string, value: string) =>
    setParams((prev) => { const next = new URLSearchParams(prev); if (value) next.set(key, value); else next.delete(key); if (key !== "page") next.delete("page"); return next; }, { replace: key === "search" });

  const all = flatten(departmentTree(departments));
  const search = fold(params.get("search") ?? ""), level = params.get("level") ?? "";
  const found = all.filter((d) => (!level || d.level === Number(level)) && (fold(d.nameEn).includes(search) || fold(d.nameAr).includes(search)));
  const page = Math.min(Math.max(1, Number(params.get("page")) || 1), Math.max(1, Math.ceil(found.length / PAGE_SIZE)));
  const add = can("organization", "create") && <Button icon="plus" onClick={() => setOpen({ kind: "add" })}>{t("org.add")}</Button>;

  return (
    <>
      <OrganizationHeader organization={organization} actions={all.length > 0 && add} />
      {all.length === 0 ? <div className="rounded-lg bg-surface"><StateMessage art={emptyList} title={t("org.empty")} actions={add}>{t("org.emptyHint")}</StateMessage></div> : (
        <>
          <div className="mb-18 flex flex-wrap gap-8">
            <Search label={t("org.search")} value={params.get("search") ?? ""} onChange={(v) => filter("search", v)} />
            <FilterSelect label={t("org.level")} value={level} onChange={(v) => filter("level", v)}
              options={[{ value: "", label: t("people.all") }, ...Array.from({ length: Math.max(...all.map((d) => d.level)) }, (_, i) => ({ value: String(i + 1), label: format.number(i + 1) }))]} />
          </div>
          <Table label={t("org.departments")} rows={found.slice((page - 1) * PAGE_SIZE, page * PAGE_SIZE)} rowKey={(d) => d.id}
            empty={<StateMessage art={noResults} title={t("org.none")} actions={<Button onClick={() => setParams({})}>{t("people.clear")}</Button>} />}
            columns={[
              { key: "name", header: t("people.department"), className: "max-md:w-full max-md:max-w-0", cell: (d) => <TwoLine title={names.department(d)} sub={t("org.children", { count: d.children })} lead={<IconTile icon="building-2" size={34} />} /> },
              { key: "manager", header: t("org.manager"), secondary: true, cell: (d) => (d.managerName ? <TwoLine title={d.managerName} lead={<Avatar name={d.managerName} size={34} />} /> : <span className="text-muted">{t("org.notSet")}</span>) },
              { key: "people", header: t("people.title"), cell: (d) => format.number(d.people) },
              { key: "quota", header: t("org.quota"), secondary: true, cell: (d) => <span className="text-muted">{d.quotaBytes ? format.bytes(d.quotaBytes) : t("groups.noQuota")}</span> },
              { key: "menu", header: <span className="sr-only">{t("people.actions", { name: "" })}</span>, className: "w-60", cell: (d) => {
                const items = [
                  can("organization", "change") && { label: t("people.edit"), icon: "pencil" as const, onSelect: () => setOpen({ kind: "edit", department: d }) },
                  can("organization", "delete") && { label: t("org.delete"), icon: "trash-2" as const, danger: true, onSelect: () => setOpen({ kind: "delete", department: d }) },
                ].filter((x) => x !== false && x !== undefined);
                return items.length > 0 && <Menu label={t("people.actions", { name: names.department(d) })} items={items} />;
              } },
            ]} />
          <Pagination page={page} pageSize={PAGE_SIZE} total={found.length} summary={(from, to) => t("people.range", { from, to, total: found.length })} onPage={(p) => filter("page", String(p))} />
        </>
      )}
      {open?.kind === "add" && <DepartmentForm departments={departments} onClose={() => setOpen(null)} />}
      {open?.kind === "edit" && <DepartmentForm department={open.department} departments={departments} onClose={() => setOpen(null)} />}
      {open?.kind === "delete" && <DeleteDepartment department={open.department} onClose={() => setOpen(null)} />}
    </>
  );
}
