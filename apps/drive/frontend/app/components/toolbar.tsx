import { useCallback, useEffect, useState, type ReactNode } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { FilterSelect, Icon, IconButton, SearchInput, cx } from "@riwaq/ui";
import { api, type Page } from "../lib/api";
import { useMe } from "../lib/place";
import type { ViewMode } from "./browser";

const VIEW_KEY = "riwaq.drive.view";

/** Grid or list, remembered on this device. */
export function useView(): [ViewMode, (v: ViewMode) => void] {
  const [view, setView] = useState<ViewMode>(() => (typeof localStorage !== "undefined" && localStorage.getItem(VIEW_KEY) === "list" ? "list" : "grid"));
  return [view, (v) => { localStorage.setItem(VIEW_KEY, v); setView(v); }];
}

/** The order of a folder's items, kept in the address so that it survives a reload and can be shared. */
export function useSort() {
  const [params, setParams] = useSearchParams();
  const sort = params.get("sort") ?? "name";
  const order = params.get("order") === "desc" ? "desc" : "asc";
  const set = (value: string) => {
    const [s, o] = value.split(":");
    setParams((p) => { p.set("sort", s!); p.set("order", o!); return p; }, { replace: true });
  };
  return { sort, order, value: `${sort}:${order}`, set };
}

export const sortParams = (url: URL) => ({ sort: url.searchParams.get("sort") ?? "name", order: url.searchParams.get("order") === "desc" ? "desc" : "asc" });

/** The page the loader gave, and the next ones loaded as the person scrolls. */
export function usePaged(first: Page, path: string, query: Record<string, string | number | null | undefined>) {
  const [items, setItems] = useState(first.items);
  const [next, setNext] = useState(first.next);
  const [busy, setBusy] = useState(false);
  useEffect(() => { setItems(first.items); setNext(first.next); }, [first]);
  const key = JSON.stringify(query);
  const more = useCallback(async () => {
    if (!next || busy) return;
    setBusy(true);
    try {
      const page = await api.get<Page>(path, { ...JSON.parse(key), cursor: next });
      setItems((all) => [...all, ...page.items.filter((i) => !all.some((x) => x.id === i.id))]);
      setNext(page.next);
    } finally { setBusy(false); }
  }, [next, busy, path, key]);
  return { items, more: Boolean(next), loadMore: more };
}

/** Advanced search opened from a folder or a drive starts in it. */
function here(path: string, me: string) {
  const folder = /^\/folders\/([\w-]+)/.exec(path)?.[1], drive = /^\/drives\/([\w-]+)/.exec(path)?.[1];
  return folder ? `&place=${folder}` : drive ? `&drive=${drive}` : path.startsWith("/my-drive") ? `&drive=${me}` : "";
}

/** The row under a page's title: search, order and view. A selection takes its place, at the same height. */
export function Controls({ view, onView, sort, extra }: { view?: ViewMode; onView?: (v: ViewMode) => void; sort?: boolean; extra?: ReactNode }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const me = useMe();
  const order = useSort();
  return (
    <div className="flex w-full items-center gap-8">
      <form role="search" className="min-w-0 flex-1 max-md:hidden"
        onSubmit={(e) => { e.preventDefault(); const q = String(new FormData(e.currentTarget).get("q")).trim(); if (q) navigate(`/search?q=${encodeURIComponent(q)}`); }}>
        <SearchInput name="q" label={t("search.placeholder")} className="h-52" />
      </form>
      <span className="flex-1 md:hidden" />
      <IconButton icon="search" label={t("search.label")} className="md:hidden" onClick={() => navigate("/search")} />
      <IconButton icon="sliders-horizontal" kind="outline" size={44} label={t("search.advanced")} aria-haspopup="dialog" className="max-md:hidden"
        onClick={() => navigate(`/search?advanced=1${here(pathname, me.id)}`)} />
      {sort && (
        <FilterSelect label={t("sort.label")} value={order.value} onChange={order.set} options={[
          { value: "name:asc", label: t("sort.nameAsc") }, { value: "name:desc", label: t("sort.nameDesc") },
          { value: "modified:desc", label: t("sort.newest") }, { value: "modified:asc", label: t("sort.oldest") },
          { value: "size:desc", label: t("sort.largest") }, { value: "size:asc", label: t("sort.smallest") },
        ]} />
      )}
      {view && onView && (
        <div role="group" aria-label={t("view.label")} className="flex shrink-0 rounded-pill bg-surface p-2">
          {(["grid", "list"] as const).map((v) => (
            <button key={v} type="button" aria-pressed={view === v} aria-label={t(`view.${v}`)} title={t(`view.${v}`)} onClick={() => onView(v)}
              className={cx("flex size-40 items-center justify-center rounded-pill", view === v ? "bg-ink text-on-dark" : "hover:bg-lav-soft")}>
              <Icon name={v === "grid" ? "layout-grid" : "list"} size={18} />
            </button>
          ))}
        </div>
      )}
      {extra}
    </div>
  );
}
