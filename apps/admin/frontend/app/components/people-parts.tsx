import { useEffect, useRef, useState, type ReactNode } from "react";
import { useLocation, useNavigation } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Icon, IconTile, SearchInput, Tabs, TwoLine } from "@riwaq/ui";
import { api, type Department, type GroupRow, type PersonRow } from "../lib/api";
import { fullName } from "../lib/full-name";
import { useCan } from "../lib/me";

export function PeopleTabs({ actions }: { actions?: ReactNode }) {
  const { t } = useI18n();
  const can = useCan();
  const items = [
    can("people", "view") && { to: "/people", label: t("people.title") },
    can("groups", "view") && { to: "/groups", label: t("groups.title") },
    can("roles", "view") && { to: "/roles", label: t("rolesPage.title") },
    can("roles", "view") && { to: "/reviews", label: t("review.title") },
  ].filter((x) => x !== false);
  return <Tabs label={t("people.title")} items={items} actions={actions} />;
}

/** Waits until typing stops, so that each letter does not become a request. */
export function Search({ label, value, onChange, className = "w-280 max-md:w-full", inset }: { inset?: boolean; label: string; value: string; onChange: (v: string) => void; className?: string }) {
  const [text, setText] = useState(value);
  const here = useLocation().pathname, next = useNavigation().location?.pathname;
  const leaving = next !== undefined && next !== here;
  useEffect(() => setText(value), [value]);
  const send = useRef(onChange), timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => { send.current = onChange; });
  useEffect(() => {
    if (text.trim() === value || leaving) return; // A late search must not call back someone who opened a result.
    timer.current = setTimeout(() => send.current(text.trim()), 300);
    return () => clearTimeout(timer.current);
  }, [text, value, leaving]);
  // Leaving the field searches at once, so that nothing is still waiting when the next click opens a page.
  const now = () => { clearTimeout(timer.current); if (text.trim() !== value && !leaving) onChange(text.trim()); };
  return <SearchInput label={label} inset={inset} value={text} onChange={(e) => setText(e.target.value)} onBlur={now} className={className} />;
}

/** Names that the server stores as keys are translated here, names that people typed are shown as they are. */
export function useNames() {
  const { t, lang } = useI18n();
  return {
    role: (r: { key: string | null; name: string }) => (r.key ? t(`roles.${r.key}`) : r.name),
    group: (g: { kind: string; name: string }) => (g.kind === "everyone" ? t("groups.everyone") : g.name),
    groupAbout: (g: { kind: string; description: string }) => (g.kind === "everyone" && !g.description ? t("groups.everyoneHint") : g.description),
    department: (d: { nameEn: string; nameAr: string }) => (lang === "ar" ? d.nameAr : d.nameEn),
  };
}

export function departmentOptions(departments: Department[], lang: string, none: string) {
  return [{ value: "", label: none }, ...departments.map((d) => ({ value: d.id, label: lang === "ar" ? d.nameAr : d.nameEn }))];
}

export type Pick = { kind: "person" | "group"; id: string; title: string; sub: string };

/** Search with results to choose from. `multiple` keeps the list open and shows what was chosen. */
export function Picker({ picked, onChange, groups, multiple, exclude = [] }: { picked: Pick[]; onChange: (next: Pick[]) => void; groups?: boolean; multiple?: boolean; exclude?: string[] }) {
  const { t } = useI18n();
  const names = useNames();
  const [search, setSearch] = useState("");
  const [found, setFound] = useState<Pick[] | null>(null);
  useEffect(() => {
    if (!search) return setFound(null);
    const stop = new AbortController();
    Promise.all([
      api.get<Page<PersonRow>>("/people", { search, pageSize: 8 }, stop.signal),
      groups ? api.get<Page<GroupRow>>("/groups", { search, pageSize: 8 }, stop.signal).catch(() => ({ items: [] as GroupRow[] })) : { items: [] as GroupRow[] },
    ]).then(([p, g]) => setFound([
      ...p.items.map((x) => ({ kind: "person" as const, id: x.id, title: fullName(x), sub: x.email })),
      ...g.items.filter((x) => x.kind !== "everyone").map((x) => ({ kind: "group" as const, id: x.id, title: names.group(x), sub: t("groups.people", { count: x.people }) })),
    ]), () => { if (!stop.signal.aborted) setFound([]); });
    return () => stop.abort();
    // `names` and `t` only change with the language.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [search, groups]);

  const row = (p: Pick, action: ReactNode, onClick: () => void, label?: string) => (
    <li key={p.id}>
      <button type="button" aria-label={label} onClick={onClick} className="flex w-full items-center justify-between gap-12 rounded-md p-8 text-start hover:bg-canvas">
        <TwoLine title={p.title} sub={p.sub} lead={p.kind === "person" ? <Avatar name={p.title} size={34} /> : <IconTile icon="users" size={34} />} />{action}
      </button>
    </li>
  );
  const choose = (p: Pick) => { onChange(multiple ? [...picked, p] : [p]); if (!multiple) setSearch(""); };
  const open = found?.filter((p) => !exclude.includes(p.id) && !picked.some((x) => x.id === p.id));
  return (
    <div>
      <Search label={t(groups ? "picker.searchBoth" : "picker.search")} value={search} onChange={setSearch} inset className="w-full" />
      {open && <ul aria-label={t("picker.results")} className="mt-8">{open.map((p) => row(p, <Icon name="plus" size={16} />, () => choose(p)))}{found?.length === 0 && <li className="p-8 text-small text-muted">{t("picker.none")}</li>}</ul>}
      {picked.length > 0 && (
        <ul aria-label={t("picker.chosen")} className="mt-8 border-t border-line pt-8">
          {picked.map((p) => row(p, <Icon name="x" size={16} />, () => onChange(picked.filter((x) => x.id !== p.id)), t("picker.remove", { name: p.title })))}
        </ul>
      )}
    </div>
  );
}
