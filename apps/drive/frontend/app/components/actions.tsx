import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { useRevalidator, useSearchParams } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Button, Dialog, Field, Icon, Spinner, TextInput, useToast, cx } from "@riwaq/ui";
import { api, archiveURL, contentURL, type Item, type Page, type Result } from "../lib/api";
import { FileIcon } from "./file-icon";
import { Previewer } from "./preview";
import { ShareDialog } from "./share";

export type Actions = {
  newFolder: (parentId: string | null, spaceId?: string | null) => void;
  share: (item: Item) => void;
  rename: (item: Item) => void;
  move: (items: Item[], to?: string | null) => void;
  copy: (items: Item[]) => void;
  duplicate: (items: Item[]) => void;
  trash: (items: Item[]) => void;
  star: (items: Item[], on: boolean) => void;
  download: (items: Item[]) => void;
  details: (item: Item | null) => void;
  detailsId: string | null;
  /** Shows a file over everything; the arrows go through the files of `list`. */
  preview: (item: Item, list?: Item[]) => void;
};

const Ctx = createContext<Actions | null>(null);

function groupBy<T, K>(list: T[], key: (x: T) => K) {
  const out = new Map<K, T[]>();
  for (const x of list) { const k = key(x); out.set(k, [...(out.get(k) ?? []), x]); }
  return out;
}
export const useActions = () => useContext(Ctx)!;

type Open =
  | { kind: "name"; mode: "new" | "rename"; parentId: string | null; spaceId?: string | null; item?: Item }
  | { kind: "share"; item: Item }
  | { kind: "preview"; item: Item; list: Item[] }
  | { kind: "pick"; mode: "move" | "copy"; items: Item[] }
  | { kind: "trash"; items: Item[] };

/** Says how an operation on several items went: all done, or which failed and why. */
function useReport() {
  const { t, format } = useI18n();
  const toast = useToast();
  return useCallback((verb: string, results: Result[], undo?: () => void) => {
    const failed = results.filter((r) => !r.ok);
    const done = results.length - failed.length;
    if (!failed.length) return toast({ text: t(`done.${verb}`, { count: done, n: done }), action: undo && { label: t("actions.undo"), run: undo } });
    const reason = t(`errors.${failed[0]!.code}`) === `errors.${failed[0]!.code}` ? t("errors.other") : t(`errors.${failed[0]!.code}`);
    toast({ tone: "bad", text: done ? t("done.partly", { done: format.number(done), failed: format.number(failed.length), reason }) : t("done.none", { reason }) });
  }, [t, format, toast]);
}

export function ActionsProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const toast = useToast();
  const { revalidate } = useRevalidator();
  const report = useReport();
  const [open, setOpen] = useState<Open | null>(null);
  const [detailsId, setDetailsId] = useState<string | null>(null);
  const [sharing, setSharing] = useState<Item | null>(null); // from the previewer, which stays open beneath

  const fail = useCallback((err: unknown) => {
    const code = err instanceof ApiError ? err.code : "network";
    toast({ tone: "bad", text: t(`errors.${code}`) === `errors.${code}` ? t("errors.other") : t(`errors.${code}`) });
  }, [t, toast]);

  // ?open=<id> opens that file, as from its folder: how Meet links to a recording. Drive decides whether the person
  // may see it; one they may not is not found, the same as one that doesn't exist.
  const [params, setParams] = useSearchParams();
  const opening = params.get("open");
  useEffect(() => {
    if (!opening) return;
    setParams((p) => { p.delete("open"); return p; }, { replace: true });
    api.get<Item>(`/items/${opening}`).then((item) => setOpen({ kind: "preview", item, list: [item] }), fail);
  }, [opening, setParams, fail]);

  const many = useCallback(async (path: string, body: object) => (await api.post<{ results: Result[] }>(path, body)).results, []);

  const move = useCallback(async (items: Item[], to?: string | null) => {
    if (to === undefined) return setOpen({ kind: "pick", mode: "move", items });
    const from = new Map(items.map((i) => [i.id, i.parentId]));
    try {
      const results = await many("/items/move", { ids: items.map((i) => i.id), to, conflict: "rename" });
      revalidate();
      // Undo puts each item back where it was.
      report("move", results, async () => {
        for (const [parent, ids] of groupBy(results.filter((r) => r.ok), (r) => from.get(r.id) ?? null)) {
          await many("/items/move", { ids: ids.map((r) => r.id), to: parent, conflict: "rename" }).catch(fail);
        }
        revalidate();
      });
    } catch (err) { fail(err); }
  }, [many, revalidate, report, fail]);

  const actions = useMemo<Actions>(() => ({
    newFolder: (parentId, spaceId) => setOpen({ kind: "name", mode: "new", parentId, spaceId }),
    share: (item) => setOpen({ kind: "share", item }),
    rename: (item) => setOpen({ kind: "name", mode: "rename", parentId: item.parentId, item }),
    move: (items, to) => void move(items, to),
    copy: (items) => setOpen({ kind: "pick", mode: "copy", items }),
    duplicate: async (items) => {
      try {
        // A copy next to each item. Items in different folders are copied into their own folder.
        const all: Result[] = [];
        for (const [parent, group] of groupBy(items, (i) => i.parentId)) all.push(...await many("/items/copy", { ids: group.map((i) => i.id), to: parent }));
        revalidate();
        report("duplicate", all);
      } catch (err) { fail(err); }
    },
    trash: (items) => setOpen({ kind: "trash", items }),
    star: async (items, on) => {
      try {
        await Promise.all(items.map((i) => on ? api.put(`/items/${i.id}/favorite`) : api.delete(`/items/${i.id}/favorite`)));
        revalidate();
        toast({ text: t(on ? "done.starred" : "done.unstarred") });
      } catch (err) { fail(err); }
    },
    download: (items) => {
      const locked = items.find((i) => i.locked);
      if (locked) {
        toast({ tone: "bad", text: t(`errors.${locked.locked}`) });
        return;
      }
      const one = items.length === 1 && items[0]!.kind === "file";
      if (!one) toast({ tone: "info", text: t("done.preparingDownload") });
      // The browser downloads it with the session cookie; the server sends it as an attachment.
      const a = document.createElement("a");
      a.href = one ? contentURL(items[0]!.id) : archiveURL(items.map((i) => i.id));
      a.download = "";
      document.body.append(a);
      a.click();
      a.remove();
    },
    details: (item) => setDetailsId(item?.id ?? null),
    detailsId,
    preview: (item, list) => setOpen({ kind: "preview", item, list: list ?? [item] }),
  }), [move, many, revalidate, report, fail, toast, t, detailsId]);

  return (
    <Ctx value={actions}>
      {children}
      {open?.kind === "name" && <NameDialog open={open} onClose={() => setOpen(null)} onDone={(text) => { setOpen(null); revalidate(); toast({ text }); }} />}
      {open?.kind === "share" && <ShareDialog item={open.item} onClose={() => { setOpen(null); revalidate(); }} />}
      {open?.kind === "preview" && (
        <Previewer item={open.item} list={open.list} onClose={() => { setOpen(null); revalidate(); }}
          onStar={(it, on) => actions.star([it], on)} onShare={(it) => setSharing(it)} />
      )}
      {sharing && <ShareDialog item={sharing} onClose={() => setSharing(null)} />}
      {open?.kind === "pick" && (
        <FolderPicker mode={open.mode} items={open.items} onClose={() => setOpen(null)} onPick={async (to) => {
          setOpen(null);
          if (open.mode === "move") return move(open.items, to);
          try { report("copy", await many("/items/copy", { ids: open.items.map((i) => i.id), to })); revalidate(); } catch (err) { fail(err); }
        }} />
      )}
      {open?.kind === "trash" && (
        <TrashDialog items={open.items} onClose={() => setOpen(null)} onConfirm={async () => {
          setOpen(null);
          try {
            const ids = open.items.map((i) => i.id);
            const results = await many("/items/trash", { ids });
            if (open.items.some((i) => i.id === detailsId)) setDetailsId(null);
            revalidate();
            report("trash", results, async () => { await many("/items/restore", { ids: results.filter((r) => r.ok).map((r) => r.id) }).catch(fail); revalidate(); });
          } catch (err) { fail(err); }
        }} />
      )}
    </Ctx>
  );
}

function NameDialog({ open, onClose, onDone }: { open: Extract<Open, { kind: "name" }>; onClose: () => void; onDone: (text: string) => void }) {
  const { t } = useI18n();
  const renaming = open.mode === "rename";
  const [name, setName] = useState(renaming ? open.item!.name : t("dialogs.untitledFolder"));
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [suggestion, setSuggestion] = useState<string | null>(null);
  const submit = async () => {
    setBusy(true);
    setError(null);
    try {
      if (renaming) await api.patch(`/items/${open.item!.id}`, { name });
      else await api.post("/folders", { parentId: open.parentId, spaceId: open.parentId ? undefined : open.spaceId ?? undefined, name });
      onDone(renaming ? t("done.renamed") : t("done.folderCreated"));
    } catch (err) {
      if (err instanceof ApiError && err.code === "name_taken") {
        setSuggestion(err.problem.fields?.suggestion ?? null);
        setError(t("errors.name_taken"));
      } else if (err instanceof ApiError && err.problem.fields?.name) setError(t(`dialogs.nameError.${err.problem.fields.name}`));
      else setError(err instanceof ApiError ? t("errors.other") : t("errors.network"));
    } finally { setBusy(false); }
  };
  return (
    <Dialog title={renaming ? t("dialogs.renameTitle") : t("dialogs.newFolderTitle")} onClose={onClose} onSubmit={submit} width={440}
      footer={<><Button kind="secondary" onClick={onClose}>{t("dialogs.cancel")}</Button><Button type="submit" loading={busy} disabled={!name.trim()}>{renaming ? t("dialogs.rename") : t("dialogs.create")}</Button></>}>
      <Field label={t("dialogs.name")} error={error}>
        <TextInput dir="auto" autoFocus value={name} maxLength={255} onChange={(e) => setName(e.target.value)}
          onFocus={(e) => { const dot = renaming && open.item!.kind === "file" ? e.target.value.lastIndexOf(".") : -1; e.target.setSelectionRange(0, dot > 0 ? dot : e.target.value.length); }} />
      </Field>
      {suggestion && error && (
        <button type="button" className="self-start text-small text-violet underline" onClick={() => { setName(suggestion); setError(null); setSuggestion(null); }}>{t("dialogs.use", { name: suggestion })}</button>
      )}
    </Dialog>
  );
}

/** Choose a folder of My Drive, going in and out of folders. */
function FolderPicker({ mode, items, onClose, onPick }: { mode: "move" | "copy"; items: Item[]; onClose: () => void; onPick: (to: string | null) => void }) {
  const { t } = useI18n();
  const [path, setPath] = useState<{ id: string | null; name: string }[]>([{ id: null, name: t("nav.myDrive") }]);
  const [folders, setFolders] = useState<Item[] | null>(null);
  const [error, setError] = useState(false);
  const here = path[path.length - 1]!;
  const moving = new Set(items.map((i) => i.id));
  useEffect(() => {
    let live = true;
    setFolders(null);
    // Folders come first, so the first pages hold them all for any ordinary folder.
    (async () => {
      const out: Item[] = [];
      for (let cursor = ""; ;) {
        const page = await api.get<Page>("/items", { folder: here.id, sort: "name", size: 200, cursor });
        out.push(...page.items.filter((i) => i.kind === "folder"));
        if (!page.next || page.items.some((i) => i.kind !== "folder")) break;
        cursor = page.next;
      }
      if (live) setFolders(out);
    })().catch(() => live && setError(true));
    return () => { live = false; };
  }, [here.id]);
  const same = mode === "move" && items.every((i) => i.parentId === here.id);
  return (
    <Dialog title={t(mode === "move" ? "dialogs.moveTitle" : "dialogs.copyTitle", { n: items.length, name: items[0]!.name })} onClose={onClose} width={520}
      footer={<><Button kind="secondary" onClick={onClose}>{t("dialogs.cancel")}</Button><Button disabled={same} onClick={() => onPick(here.id)}>{t(mode === "move" ? "dialogs.moveHere" : "dialogs.copyHere")}</Button></>}>
      <nav aria-label={t("dialogs.where")} className="flex flex-wrap items-center gap-4 text-small">
        {path.map((p, i) => (
          <span key={p.id ?? "top"} className="flex items-center gap-4">
            {i > 0 && <Icon name="chevron-right" size={14} className="flip-rtl text-muted" />}
            <button type="button" disabled={i === path.length - 1} onClick={() => setPath(path.slice(0, i + 1))} className="rounded-xs px-4 hover:underline disabled:font-medium disabled:no-underline"><bdi>{p.name}</bdi></button>
          </span>
        ))}
      </nav>
      <ul className="flex min-h-200 flex-col rounded-lg ring-1 ring-line">
        {error && <li className="p-16 text-small text-bad">{t("errors.other")}</li>}
        {!folders && !error && <li className="flex flex-1 items-center justify-center p-24"><Spinner /></li>}
        {folders?.length === 0 && <li className="p-16 text-small text-muted">{t("dialogs.noFolders")}</li>}
        {folders?.map((f) => (
          <li key={f.id}>
            <button type="button" disabled={moving.has(f.id)} onClick={() => setPath([...path, { id: f.id, name: f.name }])}
              className="flex h-52 w-full items-center gap-12 px-14 text-start text-body hover:bg-canvas disabled:opacity-45">
              <FileIcon item={f} size={36} /><span dir="auto" className="min-w-0 flex-1 truncate">{f.name}</span><Icon name="chevron-right" size={16} className="flip-rtl text-muted" />
            </button>
          </li>
        ))}
      </ul>
    </Dialog>
  );
}

function TrashDialog({ items, onClose, onConfirm }: { items: Item[]; onClose: () => void; onConfirm: () => void }) {
  const { t, format } = useI18n();
  const { limits } = useDriveLimits();
  return (
    <Dialog tone="bad" icon="trash-2" title={items.length === 1 ? t("dialogs.trashOne", { name: items[0]!.name }) : t("dialogs.trashMany", { n: format.number(items.length) })}
      description={t("dialogs.trashHint", { days: format.number(limits.trashDays) })} onClose={onClose} onSubmit={onConfirm} width={440}
      footer={<><Button kind="secondary" onClick={onClose}>{t("dialogs.cancel")}</Button><Button type="submit" kind="danger" autoFocus>{t("actions.trash")}</Button></>}>
      {items.length > 1 && (
        <ul className={cx("flex max-h-200 flex-col gap-6 overflow-y-auto")}>
          {items.slice(0, 50).map((i) => <li key={i.id} className="flex items-center gap-10 text-small"><FileIcon item={i} size={36} /><bdi className="truncate">{i.name}</bdi></li>)}
        </ul>
      )}
    </Dialog>
  );
}

// The organization's limits, set by the layout from /me.
const LimitsCtx = createContext<{ limits: { maxFileBytes: number; blocked: string[] | null; trashDays: number } }>({ limits: { maxFileBytes: 0, blocked: null, trashDays: 30 } });
export const LimitsProvider = LimitsCtx;
export const useDriveLimits = () => useContext(LimitsCtx);
