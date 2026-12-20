import trashEmpty from "@riwaq/assets/illustrations/trash-empty.svg";
import { useEffect, useState } from "react";
import { useLoaderData, useParams, useRevalidator, useRouteError, type ClientLoaderFunctionArgs } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Badge, Button, Dialog, SelectionToolbar, StateMessage, Table, useToast } from "@riwaq/ui";
import { useDriveLimits } from "../components/actions";
import { LockMark } from "../components/browser";
import { FileIcon } from "../components/file-icon";
import { Problem } from "../components/problem";
import { usePaged } from "../components/toolbar";
import { api, type Item, type Page, type Result } from "../lib/api";

// Under /drives/:id, the trash of that Shared Drive, for those who manage it.
export async function clientLoader({ params }: ClientLoaderFunctionArgs) {
  return api.get<Page>("/trash", { size: 100, space: params.id });
}

type Confirm = { kind: "delete"; items: Item[] } | { kind: "empty" };

/** What the person put in the trash, until they restore it or the days run out. */
export default function Trash() {
  const { t, format } = useI18n();
  const toast = useToast();
  const { limits } = useDriveLimits();
  const { revalidate } = useRevalidator();
  const first = useLoaderData<typeof clientLoader>();
  const space = useParams().id;
  const list = usePaged(first, "/trash", { size: 100, space });
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [confirm, setConfirm] = useState<Confirm | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => { document.title = `${t("nav.trash")} \u00b7 ${t("brand.drive")}`; }, [t]);
  useEffect(() => { setSelected(new Set()); }, [first]);

  const chosen = list.items.filter((i) => selected.has(i.id));
  const daysLeft = (it: Item) => Math.max(0, Math.ceil((new Date(it.trashedAt!).getTime() + limits.trashDays * 86_400_000 - Date.now()) / 86_400_000));
  const fail = (err: unknown) => toast({ tone: "bad", text: err instanceof ApiError ? t("errors.other") : t("errors.network") });
  const report = (verb: string, results: Result[]) => {
    const failed = results.filter((r) => !r.ok).length;
    toast(failed ? { tone: "bad", text: t("done.partly", { done: format.number(results.length - failed), failed: format.number(failed), reason: t("errors.other") }) }
      : { text: t(`done.${verb}`, { count: results.length, n: results.length }) });
  };

  const restore = async (items: Item[]) => {
    try {
      const { results } = await api.post<{ results: (Result & { item?: { moved: boolean; renamed: boolean } })[] }>("/items/restore", { ids: items.map((i) => i.id) });
      report("restore", results);
      // Said once when something could not go back where it was.
      if (results.some((r) => r.item?.moved)) toast({ tone: "info", text: t("trash.movedToTop") });
      else if (results.some((r) => r.item?.renamed)) toast({ tone: "info", text: t("trash.renamed") });
      revalidate();
    } catch (err) { fail(err); }
  };
  const run = async () => {
    if (!confirm) return;
    setBusy(true);
    try {
      if (confirm.kind === "empty") {
        const { deleted } = await api.post<{ deleted: number }>(space ? `/trash/empty?space=${space}` : "/trash/empty");
        toast({ text: t("done.emptied", { n: format.number(deleted) }) });
      } else report("delete", (await api.post<{ results: Result[] }>("/items/delete", { ids: confirm.items.map((i) => i.id) })).results);
      revalidate();
    } catch (err) { fail(err); } finally { setBusy(false); setConfirm(null); }
  };

  return (
    <>
      <div className="mb-20 flex flex-wrap items-end justify-between gap-12">
        <div>
          {space ? <h2 className="text-section">{t("nav.trash")}</h2> : <h1 className="text-page">{t("nav.trash")}</h1>}
          <p className="text-small text-muted">{t("trash.hint", { days: format.number(limits.trashDays) })}</p>
        </div>
        {list.items.length > 0 && <Button kind="secondary" icon="trash-2" onClick={() => setConfirm({ kind: "empty" })}>{t("trash.empty")}</Button>}
      </div>
      {chosen.length > 0 && (
        <SelectionToolbar count={t("browser.selected", { n: format.number(chosen.length) })}
          onClear={<Button kind="ghost" className="text-on-dark hover:bg-ink-2" onClick={() => setSelected(new Set())}>{t("browser.clear")}</Button>}>
          <Button kind="accent" icon="rotate-ccw" onClick={() => void restore(chosen)}>{t("trash.restore")}</Button>
          <Button kind="ghost" icon="trash-2" className="text-on-dark hover:bg-ink-2" onClick={() => setConfirm({ kind: "delete", items: chosen })}>{t("trash.deleteForGood")}</Button>
        </SelectionToolbar>
      )}
      <Table label={t("nav.trash")} rows={list.items} rowKey={(i) => i.id}
        selection={{ selected, onChange: setSelected, label: (id) => t("browser.select", { name: list.items.find((i) => i.id === id)?.name ?? "" }) }}
        empty={<StateMessage art={trashEmpty} title={t("trash.none")}>{t("trash.noneHint", { days: format.number(limits.trashDays) })}</StateMessage>}
        columns={[
          { key: "name", header: t("browser.name"), cell: (i) => <span className="flex min-w-0 items-center gap-12"><FileIcon item={i} size={36} /><bdi className="truncate font-medium">{i.name}</bdi><LockMark it={i} /></span> },
          { key: "was", header: t("trash.wasIn"), secondary: true, cell: (i) => <bdi>{i.parentName ?? t("nav.myDrive")}</bdi> },
          { key: "deleted", header: t("trash.deleted"), secondary: true, cell: (i) => format.when(i.trashedAt!) },
          { key: "left", header: t("trash.goneIn"), cell: (i) => { const d = daysLeft(i); return <Badge tone={d <= 1 ? "bad" : d <= 7 ? "warn" : "neutral"}>{d <= 1 ? t("trash.tomorrow") : t("trash.days", { count: d, n: d })}</Badge>; } },
          { key: "size", header: t("browser.size"), secondary: true, cell: (i) => (i.kind === "file" ? format.bytes(i.size) : "–") },
          { key: "act", header: <span className="sr-only">{t("browser.actions")}</span>, cell: (i) => <Button kind="ghost" icon="rotate-ccw" onClick={() => void restore([i])}>{t("trash.restore")}</Button> },
        ]} />
      {list.more && <div className="mt-16 flex justify-center"><Button kind="secondary" onClick={() => void list.loadMore()}>{t("browser.more")}</Button></div>}
      {confirm && (
        <Dialog tone="bad" icon="trash-2" width={440} onClose={() => setConfirm(null)} onSubmit={run}
          title={confirm.kind === "empty" ? t("trash.emptyTitle") : confirm.items.length === 1 ? t("trash.deleteOne", { name: confirm.items[0]!.name }) : t("trash.deleteMany", { n: format.number(confirm.items.length) })}
          description={t("trash.cannotUndo")}
          footer={<><Button kind="secondary" onClick={() => setConfirm(null)}>{t("dialogs.cancel")}</Button><Button type="submit" kind="danger" loading={busy}>{confirm.kind === "empty" ? t("trash.empty") : t("trash.deleteForGood")}</Button></>} />
      )}
    </>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
