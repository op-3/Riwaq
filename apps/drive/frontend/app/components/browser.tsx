import { useEffect, useRef, useState, type DragEvent, type KeyboardEvent, type MouseEvent, type ReactNode } from "react";
import { useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Checkbox, Icon, IconButton, Spinner, cx, type IconName } from "@riwaq/ui";
import { canEdit, type Item } from "../lib/api";
import { kindOf } from "../lib/kinds";
import { useMe } from "../lib/place";
import { useActions } from "./actions";
import { FileIcon } from "./file-icon";

export type ViewMode = "grid" | "list";

type Props = {
  items: Item[];
  view: ViewMode;
  /** Columns of the list besides the name: the place, for lists that mix folders. */
  place?: boolean;
  more?: boolean;
  onMore?: () => void;
  empty?: ReactNode;
  /** Folders are separate sections in the grid, as in My Drive. */
  sections?: boolean;
  /** The page's title, and the row under it that a selection replaces. */
  title?: ReactNode;
  controls?: ReactNode;
};

type MenuAt = { x: number; y: number; items: Item[] };

/** Files and folders, as a grid or a list, with selection, menus, the keyboard and dragging onto folders. */
export function Browser({ items, view, place, more, onMore, empty, sections = true, title, controls }: Props) {
  const { t } = useI18n();
  const act = useActions();
  const navigate = useNavigate();
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [anchor, setAnchor] = useState<string | null>(null);
  const [menu, setMenu] = useState<MenuAt | null>(null);
  const [over, setOver] = useState<string | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const sentinel = useRef<HTMLDivElement>(null);

  // What is no longer listed is no longer selected.
  useEffect(() => {
    setSelected((s) => { const ids = new Set(items.map((i) => i.id)); const next = new Set([...s].filter((id) => ids.has(id))); return next.size === s.size ? s : next; });
  }, [items]);
  // The next page loads as its end comes into view.
  useEffect(() => {
    if (!more || !onMore || !sentinel.current) return;
    const io = new IntersectionObserver((e) => { if (e[0]?.isIntersecting) onMore(); }, { rootMargin: "400px" });
    io.observe(sentinel.current);
    return () => io.disconnect();
  }, [more, onMore]);

  const me = useMe();
  const chosen = items.filter((i) => selected.has(i.id));
  // A search may find what is in the trash: it is opened from the trash it is in, its own or its drive's.
  const open = (it: Item) => it.trashedAt ? navigate(it.spaceId === me.id ? "/trash" : `/drives/${it.spaceId}/trash`)
    : it.kind === "folder" ? navigate(`/folders/${it.id}`) : act.preview(it, items.filter((i) => !i.trashedAt));
  const select = (it: Item, e: { ctrlKey: boolean; metaKey: boolean; shiftKey: boolean }) => {
    if (e.shiftKey && anchor) {
      const a = items.findIndex((i) => i.id === anchor), b = items.findIndex((i) => i.id === it.id);
      setSelected(new Set(items.slice(Math.min(a, b), Math.max(a, b) + 1).map((i) => i.id)));
      return;
    }
    if (e.ctrlKey || e.metaKey) {
      const next = new Set(selected);
      if (next.has(it.id)) next.delete(it.id); else next.add(it.id);
      setSelected(next);
    } else setSelected(new Set([it.id]));
    setAnchor(it.id);
  };
  const targets = (it: Item) => (selected.has(it.id) ? chosen : [it]);

  const onContext = (e: MouseEvent, it: Item) => {
    e.preventDefault();
    if (!selected.has(it.id)) { setSelected(new Set([it.id])); setAnchor(it.id); }
    setMenu({ x: e.clientX, y: e.clientY, items: targets(it) });
  };

  const focusAt = (i: number) => box.current?.querySelectorAll<HTMLElement>("[data-item]")[i]?.focus();
  const onKey = (e: KeyboardEvent) => {
    const all = [...(box.current?.querySelectorAll<HTMLElement>("[data-item]") ?? [])];
    const at = all.indexOf(document.activeElement as HTMLElement);
    const it = items[at];
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "a") { e.preventDefault(); setSelected(new Set(items.map((i) => i.id))); return; }
    if (e.key === "Escape") { setSelected(new Set()); return; }
    if (!it) return;
    const rtl = document.documentElement.dir === "rtl";
    // In the grid, up and down move by a row: the number of cards on the first row.
    const perRow = view === "grid" ? Math.max(1, all.filter((el) => el.offsetTop === all[0]!.offsetTop && el.dataset.kind === all[0]!.dataset.kind).length) : 1;
    const step: Record<string, number> = { ArrowDown: view === "grid" ? perRow : 1, ArrowUp: view === "grid" ? -perRow : -1, ArrowRight: rtl ? -1 : 1, ArrowLeft: rtl ? 1 : -1, Home: -at, End: all.length - 1 - at };
    if (e.key in step && (view === "grid" || !e.key.startsWith("ArrowL") && !e.key.startsWith("ArrowR"))) {
      e.preventDefault();
      const next = Math.min(all.length - 1, Math.max(0, at + step[e.key]!));
      focusAt(next);
      if (e.shiftKey) select(items[next]!, { ctrlKey: false, metaKey: false, shiftKey: true });
      return;
    }
    const keys: Record<string, () => void> = {
      Enter: () => open(it),
      " ": () => select(it, { ctrlKey: true, metaKey: false, shiftKey: false }),
      Delete: () => act.trash(targets(it)),
      F2: () => act.rename(it),
      i: () => act.details(it),
      d: () => act.download(targets(it)),
      m: () => act.move(targets(it)),
      ContextMenu: () => { const r = all[at]!.getBoundingClientRect(); setMenu({ x: r.left + 24, y: r.top + 24, items: targets(it) }); },
    };
    if (e.shiftKey && e.key === "F10") keys.ContextMenu!();
    else if (keys[e.key] && !e.altKey && !e.ctrlKey && !e.metaKey) { e.preventDefault(); keys[e.key]!(); }
  };

  // Dragging selected items onto a folder moves them there.
  const drag = (e: DragEvent, it: Item) => {
    const moving = targets(it);
    e.dataTransfer.setData("application/x-riwaq-items", JSON.stringify(moving.map((m) => m.id)));
    e.dataTransfer.effectAllowed = "move";
  };
  const dropOn = (e: DragEvent, folder: Item) => {
    const raw = e.dataTransfer.getData("application/x-riwaq-items");
    setOver(null);
    if (!raw) return;
    e.preventDefault();
    e.stopPropagation();
    const ids = new Set(JSON.parse(raw) as string[]);
    if (ids.has(folder.id)) return;
    act.move(items.filter((i) => ids.has(i.id)), folder.id);
  };
  const dragOver = (e: DragEvent, folder: Item) => {
    if (folder.kind !== "folder" || !e.dataTransfer.types.includes("application/x-riwaq-items")) return;
    e.preventDefault();
    setOver(folder.id);
  };

  const common = (it: Item) => ({
    "data-item": it.id, "data-kind": it.kind, tabIndex: 0, role: "row" as const, "aria-selected": selected.has(it.id),
    draggable: canEdit(it),
    onClick: (e: MouseEvent) => select(it, e),
    onDoubleClick: () => open(it),
    onContextMenu: (e: MouseEvent) => onContext(e, it),
    onDragStart: (e: DragEvent) => drag(e, it),
    onDragOver: (e: DragEvent) => dragOver(e, it),
    onDragLeave: () => setOver(null),
    onDrop: (e: DragEvent) => dropOn(e, it),
  });

  const folders = items.filter((i) => i.kind === "folder"), files = items.filter((i) => i.kind === "file");
  const head = (title || controls) && (
    <>
      {title && <div className="mb-14">{title}</div>}
      <div className="sticky top-0 z-10 -mx-4 mb-18 flex min-h-60 items-center bg-canvas px-4 py-4">
        {chosen.length > 0 ? <SelectionBar items={chosen} onClear={() => setSelected(new Set())} /> : controls}
      </div>
    </>
  );
  if (!items.length && empty) return <>{head}{empty}</>;
  return (
    <>
    {head}
    <div ref={box} onKeyDown={onKey} role="grid" aria-label={t("browser.label")} aria-multiselectable className="pb-24">
      {!head && chosen.length > 0 && <div className="mb-14"><SelectionBar items={chosen} onClear={() => setSelected(new Set())} /></div>}
      {view === "grid" ? (
        <>
          {sections && folders.length > 0 && <h2 className="mb-14 text-card">{t("browser.folders")}</h2>}
          {folders.length > 0 && (
            <div role="rowgroup" className="mb-24 grid grid-cols-[repeat(auto-fill,minmax(220px,1fr))] gap-14">
              {folders.map((it) => (
                <div key={it.id} {...common(it)} className={cx("flex h-80 cursor-default items-center gap-14 rounded-lg bg-surface ps-16 pe-8 outline-none focus-visible:ring-2 focus-visible:ring-lav-deep aria-selected:bg-lav-soft aria-selected:ring-2 aria-selected:ring-lav-deep", over === it.id && "ring-2 ring-violet")}>
                  <FileIcon item={it} size={36} />
                  <div className="min-w-0 flex-1"><p dir="auto" className="truncate text-card">{it.name}</p></div>
                  <MenuButton it={it} open={(x, y) => setMenu({ x, y, items: targets(it) })} />
                </div>
              ))}
            </div>
          )}
          {sections && files.length > 0 && <h2 className="mb-14 text-card">{t("browser.files")}</h2>}
          <div role="rowgroup" className="grid grid-cols-[repeat(auto-fill,minmax(220px,1fr))] gap-14">
            {files.map((it) => <Card key={it.id} it={it} props={common(it)} onMenu={(x, y) => setMenu({ x, y, items: targets(it) })} />)}
          </div>
        </>
      ) : (
        <div className="overflow-hidden rounded-lg bg-surface">
          <div role="row" className="flex h-48 items-center gap-12 border-b border-line px-20 text-caption text-muted">
            <Checkbox hideLabel label={t("browser.selectAll")} checked={chosen.length > 0 && chosen.length === items.length} mixed={chosen.length > 0 && chosen.length < items.length}
              onChange={(on) => setSelected(on ? new Set(items.map((i) => i.id)) : new Set())} />
            <span role="columnheader" className="ms-44 flex-1">{t("browser.name")}</span>
            {place && <span role="columnheader" className="w-180 max-lg:hidden">{t("browser.place")}</span>}
            <span role="columnheader" className="w-160 max-md:hidden">{t("browser.owner")}</span>
            <span role="columnheader" className="w-140 max-md:hidden">{t("browser.changed")}</span>
            <span role="columnheader" className="w-100 max-md:hidden">{t("browser.size")}</span>
            <span className="w-36" />
          </div>
          <div role="rowgroup">
            {items.map((it) => <Row key={it.id} it={it} place={place} props={common(it)} selected={selected.has(it.id)}
              onCheck={(on) => { const n = new Set(selected); if (on) n.add(it.id); else n.delete(it.id); setSelected(n); setAnchor(it.id); }}
              onMenu={(x, y) => setMenu({ x, y, items: targets(it) })} />)}
          </div>
        </div>
      )}
      {more && <div ref={sentinel} className="flex justify-center py-24"><Spinner /></div>}
      {menu && <ContextMenu at={menu} onClose={() => setMenu(null)} onOpen={open} />}
    </div>
    </>
  );
}

function MenuButton({ it, open }: { it: Item; open: (x: number, y: number) => void }) {
  const { t } = useI18n();
  return (
    <IconButton icon="ellipsis-vertical" kind="ghost" label={t("browser.actionsFor", { name: it.name })} tabIndex={-1}
      onClick={(e) => { e.stopPropagation(); const r = e.currentTarget.getBoundingClientRect(); open(r.left, r.bottom + 4); }} />
  );
}

function Card({ it, props, onMenu }: { it: Item; props: object; onMenu: (x: number, y: number) => void }) {
  const { t, format } = useI18n();
  const k = kindOf(it);
  return (
    <div {...props} className="flex cursor-default flex-col gap-12 rounded-lg bg-surface p-10 outline-none [content-visibility:auto] [contain-intrinsic-size:auto_240px] focus-visible:ring-2 focus-visible:ring-lav-deep aria-selected:bg-lav-soft aria-selected:ring-2 aria-selected:ring-lav-deep">
      <div className={cx("flex h-150 items-center justify-center rounded-md", k.art)}>
        <span className={cx("flex size-64 items-center justify-center rounded-lg", k.key === "video" ? "bg-surface text-ink" : "bg-surface/80", k.tile.split(" ").find((c) => c.startsWith("text-")))}><Icon name={k.icon} size={30} /></span>
      </div>
      <div className="flex items-center gap-10 ps-4">
        <FileIcon item={it} size={36} />
        <div className="min-w-0 flex-1">
          <p className="flex items-center gap-6"><span dir="auto" className="truncate text-body font-medium">{it.name}</span><LockMark it={it} /></p>
          <p className="truncate text-caption text-muted">{it.trashedAt && `${t("search.inTrash")}, `}{format.bytes(it.size)}, {format.when(it.modifiedAt)}</p>
        </div>
        <MenuButton it={it} open={onMenu} />
      </div>
    </div>
  );
}

function Row({ it, place, props, selected, onCheck, onMenu }: { it: Item; place?: boolean; props: object; selected: boolean; onCheck: (on: boolean) => void; onMenu: (x: number, y: number) => void }) {
  const { t, format } = useI18n();
  return (
    <div {...props} className="flex h-64 cursor-default items-center gap-12 border-b border-line px-20 text-small outline-none [content-visibility:auto] [contain-intrinsic-size:auto_64px] last:border-0 focus-visible:bg-canvas aria-selected:bg-lav-soft">
      <span onClick={(e) => e.stopPropagation()}><Checkbox hideLabel label={t("browser.select", { name: it.name })} checked={selected} onChange={onCheck} /></span>
      <FileIcon item={it} size={36} />
      <span className="min-w-0 flex-1">
        <span className="flex items-center gap-6"><span dir="auto" className="truncate text-body font-medium">{it.name}</span><LockMark it={it} /></span>
        <span className="block truncate text-caption text-muted md:hidden">{it.trashedAt && `${t("search.inTrash")}, `}{format.when(it.modifiedAt)}{it.kind === "file" && `, ${format.bytes(it.size)}`}</span>
      </span>
      {place && <span className="w-180 truncate max-lg:hidden">{it.trashedAt ? t("search.inTrash") : <bdi>{it.parentName ?? t("nav.myDrive")}</bdi>}</span>}
      <span className="w-160 truncate max-md:hidden"><bdi>{it.owner.name || t("browser.formerMember")}</bdi></span>
      <span className="w-140 max-md:hidden">{format.when(it.modifiedAt)}</span>
      <span className="w-100 max-md:hidden">{it.kind === "file" ? format.bytes(it.size) : "–"}</span>
      <MenuButton it={it} open={onMenu} />
    </div>
  );
}

function SelectionBar({ items, onClear }: { items: Item[]; onClear: () => void }) {
  const { t, format } = useI18n();
  const act = useActions();
  const edit = items.every(canEdit);
  const button = (icon: IconName, label: string, run: () => void) => (
    <button type="button" onClick={run} className="inline-flex h-38 items-center gap-8 rounded-pill px-12 hover:bg-ink-2"><Icon name={icon} size={16} /><span className="max-md:hidden">{label}</span></button>
  );
  return (
    <div role="toolbar" aria-label={t("browser.selected", { n: format.number(items.length) })} className="flex min-h-52 w-full flex-wrap items-center gap-4 rounded-[26px] bg-ink py-7 ps-18 pe-8 text-small font-medium text-on-dark">
      <span className="me-8">{t("browser.selected", { n: format.number(items.length) })}</span>
      {button("download", t("actions.download"), () => act.download(items))}
      {edit && button("folder-input", t("actions.move"), () => act.move(items))}
      {button("copy", t("actions.copyTo"), () => act.copy(items))}
      {button("star", t("actions.star"), () => act.star(items, !items.every((i) => i.favorite)))}
      {edit && button("trash-2", t("actions.trash"), () => act.trash(items))}
      <span className="ms-auto flex items-center gap-12">
        {/* The size of the files chosen; a folder's contents are not added up here. */}
        {items.some((i) => i.kind === "file") && <span className="text-on-dark-muted max-md:hidden">{format.bytes(items.reduce((n, i) => n + (i.kind === "file" ? i.size : 0), 0))}</span>}
        <IconButton icon="x" kind="dark" label={t("browser.clear")} onClick={onClear} />
      </span>
    </div>
  );
}

/** The menu at the pointer, for one item or the selection. */
function ContextMenu({ at, onClose, onOpen }: { at: MenuAt; onClose: () => void; onOpen: (it: Item) => void }) {
  const { t } = useI18n();
  const act = useActions();
  const ref = useRef<HTMLDivElement>(null);
  const one = at.items.length === 1 ? at.items[0]! : null;
  const edit = at.items.every(canEdit);
  useEffect(() => {
    const el = ref.current!;
    el.showPopover();
    const w = el.offsetWidth, h = el.offsetHeight;
    el.style.left = `${Math.min(at.x, innerWidth - w - 8)}px`;
    el.style.top = `${Math.max(8, Math.min(at.y, innerHeight - h - 8))}px`;
    el.querySelector<HTMLElement>("[role=menuitem]")?.focus();
  }, [at]);
  const entries: ({ icon: IconName; label: string; key?: string; run: () => void; danger?: boolean } | "-")[] = [
    ...(one ? [{ icon: "eye" as const, label: t("actions.open"), key: "Enter", run: () => onOpen(one) }] : []),
    ...(one ? [{ icon: "share-2" as const, label: one.role === "manager" || one.role === "owner" ? t("actions.share") : t("actions.whoHasAccess"), run: () => act.share(one) }] : []),
    { icon: "download", label: t("actions.download"), key: "D", run: () => act.download(at.items) },
    "-",
    ...(one && edit ? [{ icon: "pencil" as const, label: t("actions.rename"), key: "F2", run: () => act.rename(one) }] : []),
    ...(edit ? [{ icon: "folder-input" as const, label: t("actions.move"), key: "M", run: () => act.move(at.items) }] : []),
    { icon: "copy", label: t("actions.copyTo"), run: () => act.copy(at.items) },
    { icon: "square-stack", label: t("actions.duplicate"), run: () => act.duplicate(at.items) },
    at.items.every((i) => i.favorite)
      ? { icon: "star", label: t("actions.unstar"), run: () => act.star(at.items, false) }
      : { icon: "star", label: t("actions.star"), run: () => act.star(at.items, true) },
    "-",
    ...(one?.kind === "file" ? [{ icon: "history" as const, label: t("actions.versions"), run: () => act.details(one) }] : []),
    ...(one ? [{ icon: "info" as const, label: t("actions.details"), key: "I", run: () => act.details(one) }] : []),
    ...(edit ? ["-" as const, { icon: "trash-2" as const, label: t("actions.trash"), key: "Del", run: () => act.trash(at.items), danger: true }] : []),
  ];
  const move = (key: string) => {
    const all = [...ref.current!.querySelectorAll<HTMLElement>("[role=menuitem]")];
    const i = all.indexOf(document.activeElement as HTMLElement);
    all[(i + (key === "ArrowDown" ? 1 : -1) + all.length) % all.length]?.focus();
  };
  return (
    <div ref={ref} popover="auto" role="menu" aria-label={t("browser.menu")} onToggle={(e) => { if (e.newState === "closed") onClose(); }}
      onKeyDown={(e) => { if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); move(e.key); } if (e.key === "Tab") ref.current!.hidePopover(); }}
      className="fixed min-w-240 rounded-lg bg-surface p-6 shadow-popover">
      {entries.map((e, i) => e === "-"
        ? (i > 0 && entries[i - 1] !== "-" ? <div key={i} role="separator" className="mx-8 my-6 h-1 bg-line" /> : null)
        : (
          <button key={i} type="button" role="menuitem" tabIndex={-1} aria-keyshortcuts={e.key && ({ Del: "Delete", D: "d", M: "m", I: "i" } as Record<string, string>)[e.key] || e.key} onClick={() => { ref.current!.hidePopover(); e.run(); }}
            className={cx("flex h-38 w-full items-center gap-12 rounded-sm px-10 text-start text-small hover:bg-canvas focus:bg-canvas focus:outline-none", e.danger && "text-bad")}>
            <Icon name={e.icon} size={16} /><span className="flex-1">{e.label}</span>{e.key && <kbd aria-hidden className="font-sans text-caption text-faint">{e.key}</kbd>}
          </button>
        ))}
    </div>
  );
}

/** Says that a file can't be opened because of the malware scan, and why. */
export function LockMark({ it }: { it: Item }) {
  const { t } = useI18n();
  if (!it.locked) return null;
  const bad = it.locked === "quarantined";
  return (
    <span title={t(`errors.${it.locked}`)} className={cx("inline-flex h-20 shrink-0 items-center gap-4 rounded-pill px-8 text-caption", bad ? "bg-bad-bg text-bad" : "bg-warn-bg text-warn")}>
      <Icon name={bad ? "shield-alert" : "clock"} size={12} />{t(`preview.locked.${it.locked}`)}
    </span>
  );
}
