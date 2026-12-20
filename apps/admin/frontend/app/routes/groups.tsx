import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Button, FilterSelect, IconTile, PageTitle, Pagination, StateMessage } from "@riwaq/ui";
import { GroupForm } from "../components/group-form";
import { Header } from "../components/header";
import { PeopleTabs, Search, useNames } from "../components/people-parts";
import { api, type Department, type GroupRow } from "../lib/api";
import { useCan } from "../lib/me";
import type { Route } from "./+types/groups";

const PAGE_SIZE = 24;

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const q = new URL(request.url).searchParams;
  const page = Math.max(1, Number(q.get("page")) || 1);
  const [groups, departments] = await Promise.all([
    api.get<Page<GroupRow>>("/groups", { page, pageSize: PAGE_SIZE, search: q.get("search"), kind: q.get("kind") }, request.signal),
    api.get<Page<Department>>("/departments", undefined, request.signal).catch(() => ({ items: [] as Department[] })),
  ]);
  return { page, groups, departments: departments.items };
}

export default function Groups({ loaderData }: Route.ComponentProps) {
  const { page, groups, departments } = loaderData;
  const { t } = useI18n();
  const can = useCan();
  const names = useNames();
  const [params, setParams] = useSearchParams();
  const [adding, setAdding] = useState(false);
  const filter = (key: string, value: string) =>
    setParams((prev) => { const next = new URLSearchParams(prev); if (value) next.set(key, value); else next.delete(key); if (key !== "page") next.delete("page"); return next; }, { replace: key === "search" });

  return (
    <>
      <title>{`${t("groups.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("people.title")} /></Header>
      <PeopleTabs actions={can("groups", "create") && <Button icon="plus" onClick={() => setAdding(true)}>{t("groups.new")}</Button>} />
      <div className="mb-18 flex flex-wrap gap-8">
        <Search label={t("groups.search")} value={params.get("search") ?? ""} onChange={(v) => filter("search", v)} />
        <FilterSelect label={t("groups.type")} value={params.get("kind") ?? ""} onChange={(v) => filter("kind", v)}
          options={[{ value: "", label: t("people.all") }, ...["manual", "department", "everyone"].map((k) => ({ value: k, label: t(`groups.kinds.${k}`) }))]} />
      </div>
      {groups.items.length === 0
        ? <div className="rounded-lg bg-surface"><StateMessage art={noResults} title={t("people.none")} actions={<Button onClick={() => setParams({})}>{t("people.clear")}</Button>}>{t("groups.noneHint")}</StateMessage></div>
        : (
          <ul className="grid gap-14 md:grid-cols-2 lg:grid-cols-3">
            {groups.items.map((g, i) => (
              <li key={g.id}>
                <Link to={`/groups/${g.id}`} className="flex h-full flex-col rounded-lg bg-surface p-20 transition-shadow hover:ring-2 hover:ring-inset hover:ring-lav">
                  <IconTile icon="users" size={40} tone={i % 2 ? "blush" : "lav"} />
                  <span className="mt-16 text-card"><bdi>{names.group(g)}</bdi></span>
                  <span className="mt-2 text-small text-muted"><bdi>{names.groupAbout(g)}</bdi></span>
                  <span className="mt-auto pt-16 text-end text-small text-muted">{t("groups.people", { count: g.people })}</span>
                </Link>
              </li>
            ))}
          </ul>
        )}
      <Pagination page={page} pageSize={PAGE_SIZE} total={groups.total} summary={(from, to) => t("people.range", { from, to, total: groups.total })} onPage={(p) => filter("page", String(p))} />
      {adding && <GroupForm departments={departments} onClose={() => setAdding(false)} />}
    </>
  );
}
