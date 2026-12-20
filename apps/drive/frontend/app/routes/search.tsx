import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useEffect, useState } from "react";
import { Form, useLoaderData, useNavigate, useRouteError, useSearchParams, type ClientLoaderFunctionArgs } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Button, Checkbox, Dialog, Field, FilterSelect, IconButton, SearchInput, Segmented, Select, StateMessage, TextInput, cx } from "@riwaq/ui";
import { Browser } from "../components/browser";
import { Problem } from "../components/problem";
import { PeoplePicker } from "../components/share";
import { usePaged, useView } from "../components/toolbar";
import { api, type Details, type Drive, type Found, type Page } from "../lib/api";
import { useMe } from "../lib/place";

const DAYS: Record<string, number> = { week: 7, month: 30, year: 365 };
// Filters kept in the address, so a search can be reloaded and gone back to.
const KEYS = ["q", "type", "modified", "owner", "place", "drive", "sharing", "trash", "dates", "from", "to"] as const;
const QUICK = ["q", "type", "modified"];

/** A day in the reader's own time zone, as the moment it starts; "to" includes the whole day. */
const day = (s: string, next = false) => {
  const [y, m, d] = s.split("-").map(Number);
  return new Date(y!, m! - 1, d! + (next ? 1 : 0)).toISOString();
};

function query(url: URL) {
  const g = (k: string) => url.searchParams.get(k)?.trim() ?? "";
  const date = (k: string, next = false) => (/^\d{4}-\d{2}-\d{2}$/.test(g(k)) ? day(g(k), next) : "");
  const days = DAYS[g("modified")];
  const created = g("dates") === "created";
  const from = date("from"), to = date("to", true);
  const p = {
    q: g("q"), type: url.searchParams.getAll("type").filter(Boolean),
    modifiedAfter: days ? new Date(Date.now() - days * 86_400_000).toISOString() : created ? "" : from,
    modifiedBefore: created ? "" : to, createdAfter: created ? from : "", createdBefore: created ? to : "",
    owner: g("owner"), place: g("place"), drive: g("drive"), sharing: g("sharing"), trash: g("trash") === "true" ? "true" : "",
  };
  // Only what was asked is sent.
  return Object.fromEntries(Object.entries(p).filter(([, v]) => (Array.isArray(v) ? v.length : v))) as Record<string, string | string[]>;
}

export async function clientLoader({ request }: ClientLoaderFunctionArgs) {
  const url = new URL(request.url);
  const p = query(url);
  const drives = api.get<{ items: Drive[] }>("/drives").then((x) => x.items, () => [] as Drive[]);
  // The chosen folder is named in the filters; one the person may not see stops the search like any refusal.
  const place = typeof p.place === "string" ? await api.get<Details>(`/items/${p.place}`) : null;
  const page = Object.keys(p).length ? await api.get<Page>("/search", { ...p, size: 100 }) : null;
  return { page, p: { ...p, size: 100 }, place, drives: await drives, advanced: url.searchParams.get("advanced") === "1" };
}

/** Names in the person's drives, narrowed by type, owner, dates, place, sharing and the trash. Never inside files. */
export default function Search() {
  const { t } = useI18n();
  const me = useMe();
  const { page, p, place, drives, advanced } = useLoaderData<typeof clientLoader>();
  const [params, setParams] = useSearchParams();
  const [view, setView] = useView();
  const [open, setOpen] = useState(advanced);
  const list = usePaged(page ?? { items: [], next: "" }, "/search", p);
  const q = params.get("q") ?? "";
  useEffect(() => { document.title = `${q || t("search.label")} \u00b7 ${t("brand.drive")}`; }, [q, t]);
  const change = (f: (x: URLSearchParams) => void) => setParams((x) => { x.delete("advanced"); f(x); return x; }, { replace: true });
  const types = params.getAll("type");
  const more = KEYS.filter((k) => !QUICK.includes(k) && params.get(k)).length;
  return (
    <>
      <div className="mb-14 flex items-center gap-8">
        <Form role="search" method="get" className="min-w-0 max-w-560 flex-1">
          <SearchInput key={q} name="q" defaultValue={q} label={t("search.placeholder")} autoFocus={!q && !advanced} />
          {KEYS.filter((k) => k !== "q").flatMap((k) => params.getAll(k).map((v, i) => <input key={`${k}${i}`} type="hidden" name={k} value={v} />))}
        </Form>
        <IconButton icon="sliders-horizontal" kind="outline" size={44} label={t("search.advanced")} aria-haspopup="dialog" onClick={() => setOpen(true)}
          className={cx(more > 0 && "ring-2 ring-lav-deep")} />
      </div>
      <div className="mb-20 flex flex-wrap items-center gap-8">
        <FilterSelect label={t("search.type")} value={types.length === 1 ? types[0]! : types.length ? "many" : ""}
          onChange={(v) => change((x) => { x.delete("type"); if (v && v !== "many") x.set("type", v); })}
          options={[{ value: "", label: t("search.any") }, ...(types.length > 1 ? [{ value: "many", label: t("search.several", { n: types.length }) }] : []),
            ...me.types.map((x) => ({ value: x, label: x === "folder" ? t("search.folders") : t(`kinds.${x}`) }))]} />
        <FilterSelect label={t("search.modified")} value={params.get("modified") ?? ""}
          onChange={(v) => change((x) => { for (const k of ["from", "to", "dates", "modified"]) x.delete(k); if (v) x.set("modified", v); })}
          options={[{ value: "", label: params.get("from") || params.get("to") ? t("search.chosenDates") : t("search.anyTime") },
            { value: "week", label: t("search.week") }, { value: "month", label: t("search.month") }, { value: "year", label: t("search.year") }]} />
        {more > 0 && <Button kind="ghost" icon="x" onClick={() => change((x) => { for (const k of KEYS) if (!QUICK.includes(k)) x.delete(k); })}>{t("search.clearMore", { n: more })}</Button>}
        <span className="ms-auto flex rounded-pill bg-surface p-2">
          {(["grid", "list"] as const).map((v) => (
            <button key={v} type="button" aria-pressed={view === v} onClick={() => setView(v)} className="h-36 rounded-pill px-14 text-small aria-pressed:bg-ink aria-pressed:text-on-dark">{t(`view.${v}`)}</button>
          ))}
        </span>
      </div>
      {page && (
        <>
          <h1 className="mb-14 text-card" aria-live="polite">{q ? t("search.resultsFor", { q }) : t("search.results")}</h1>
          <Browser items={list.items} view={view} place sections={false} more={list.more} onMore={list.loadMore}
            empty={<div className="rounded-2xl bg-surface"><StateMessage art={noResults} title={t("search.none")}>{t("search.noneHint")}</StateMessage></div>} />
        </>
      )}
      {open && <Advanced placeName={place?.name ?? null} drives={drives} owners={page?.items.map((i) => i.owner) ?? []} onClose={() => setOpen(false)} />}
    </>
  );
}

/** Every filter at once: a dialog on a computer, a sheet from the bottom on a phone. */
function Advanced({ placeName, drives, owners, onClose }: { placeName: string | null; drives: Drive[]; owners: { id: string; name: string }[]; onClose: () => void }) {
  const { t } = useI18n();
  const me = useMe();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const g = (k: string) => params.get(k) ?? "";
  const ownerId = g("owner");
  const [q, setQ] = useState(g("q"));
  const [types, setTypes] = useState(params.getAll("type"));
  const [whose, setWhose] = useState(!ownerId ? "" : ownerId === me.id ? "me" : "person");
  // Someone chosen before keeps the name the results gave them; the address holds only their ID.
  const [owner, setOwner] = useState<Found[]>(ownerId && ownerId !== me.id
    ? [{ kind: "person", id: ownerId, name: owners.find((o) => o.id === ownerId)?.name || t("search.chosenPerson") }] : []);
  const [dates, setDates] = useState<"modified" | "created">(g("dates") === "created" ? "created" : "modified");
  const [from, setFrom] = useState(g("from"));
  const [to, setTo] = useState(g("to"));
  const [where, setWhere] = useState(g("place") ? `place:${g("place")}` : g("drive") ? `drive:${g("drive")}` : "");
  const [sharing, setSharing] = useState(g("sharing"));
  const [trash, setTrash] = useState(g("trash") === "true");
  const [tried, setTried] = useState(false);
  const late = Boolean(from && to && to < from);
  const noOwner = whose === "person" && owner.length === 0;
  const toggle = (x: string) => setTypes(types.includes(x) ? types.filter((y) => y !== x) : [...types, x]);
  const search = () => {
    setTried(true);
    if (late || noOwner) return;
    const out = new URLSearchParams();
    if (q.trim()) out.set("q", q.trim());
    for (const x of types) out.append("type", x);
    const who = whose === "me" ? me.id : whose === "person" ? owner[0]!.id : "";
    if (who) out.set("owner", who);
    if (from || to) out.set("dates", dates);
    if (from) out.set("from", from);
    if (to) out.set("to", to);
    const [kind, id] = where.split(":");
    if (kind && id) out.set(kind, id);
    if (sharing) out.set("sharing", sharing);
    if (trash) out.set("trash", "true");
    onClose();
    void navigate(`/search?${out}`);
  };
  const clear = () => { setQ(""); setTypes([]); setOwner([]); setWhose(""); setFrom(""); setTo(""); setWhere(""); setSharing(""); setTrash(false); setTried(false); };
  return (
    <Dialog title={t("search.advanced")} width={720} onClose={onClose} onSubmit={search}
      footer={<><Button kind="ghost" onClick={clear}>{t("search.clear")}</Button><Button type="submit" icon="search">{t("search.label")}</Button></>}>
      <Field label={t("search.words")}>
        <TextInput value={q} onChange={(e) => setQ(e.target.value)} dir="auto" maxLength={200} data-autofocus />
      </Field>
      <fieldset>
        <legend className="mb-8 text-small font-medium">{t("search.type")}</legend>
        <div className="flex flex-wrap gap-8">
          {me.types.map((x) => (
            <button key={x} type="button" aria-pressed={types.includes(x)} onClick={() => toggle(x)}
              className="h-40 rounded-pill bg-canvas px-16 text-small hover:bg-lav-soft aria-pressed:bg-lav aria-pressed:font-medium">
              {x === "folder" ? t("search.folders") : t(`kinds.${x}`)}
            </button>
          ))}
        </div>
      </fieldset>
      <div className="grid gap-16 md:grid-cols-2">
        <Field label={t("search.owner")}>
          <Select value={whose} onChange={(e) => setWhose(e.target.value)} options={[
            { value: "", label: t("search.anyone") }, { value: "me", label: t("search.me") }, { value: "person", label: t("search.someone") }]} />
        </Field>
        <Field label={t("search.shared")}>
          <Select value={sharing} onChange={(e) => setSharing(e.target.value)} options={[
            { value: "", label: t("search.anySharing") }, { value: "with_me", label: t("search.withMe") },
            { value: "by_me", label: t("search.byMe") }, { value: "not_shared", label: t("search.notShared") }]} />
        </Field>
      </div>
      {whose === "person" && (
        <Field label={t("search.whichPerson")} error={tried && noOwner ? t("search.choosePerson") : undefined}>
          <PeoplePicker chosen={owner} onChange={(f) => setOwner(f.filter((x) => x.kind === "person").slice(-1))} people focus={false} />
        </Field>
      )}
      <div className="flex flex-col gap-12">
        <Segmented label={t("search.dates")} value={dates} onChange={setDates}
          options={[{ value: "modified", label: t("search.modified") }, { value: "created", label: t("search.created") }]} />
        <div className="grid gap-16 md:grid-cols-2">
          <Field label={t("search.from")}><TextInput type="date" value={from} max={to || undefined} onChange={(e) => setFrom(e.target.value)} /></Field>
          <Field label={t("search.to")} error={late ? t("search.toEarly") : undefined}><TextInput type="date" value={to} min={from || undefined} onChange={(e) => setTo(e.target.value)} /></Field>
        </div>
      </div>
      <Field label={t("search.place")}>
        <Select value={where} onChange={(e) => setWhere(e.target.value)} options={[
          { value: "", label: t("search.everywhere") },
          ...(placeName && g("place") ? [{ value: `place:${g("place")}`, label: placeName }] : []),
          { value: `drive:${me.id}`, label: t("nav.myDrive") },
          ...drives.map((d) => ({ value: `drive:${d.id}`, label: d.name }))]} />
      </Field>
      <Checkbox checked={trash} onChange={setTrash} label={t("search.trash")} />
    </Dialog>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
