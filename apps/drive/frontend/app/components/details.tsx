import { useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, DataList, Dialog, Icon, IconButton, Skeleton, Spinner, cx, useToast } from "@riwaq/ui";
import { api, contentURL, type Details, type Event, type Version } from "../lib/api";
import { kindOf } from "../lib/kinds";
import { topOf, useMe } from "../lib/place";
import { uploads } from "../lib/uploads";
import { useActions } from "./actions";
import { useFail } from "./share";
import { FileIcon } from "./file-icon";

type Tab = "info" | "activity" | "versions";

/**
 * The panel beside the files with what is known about one item. It is reloaded when the item changes elsewhere
 * (`stamp` is the item's last change), so it never shows an old name or size.
 */
export function DetailsPanel({ id, stamp }: { id: string; stamp?: string }) {
  const { t } = useI18n();
  const act = useActions();
  const [tab, setTab] = useState<Tab>("info");
  const [d, setD] = useState<Details | null>(null);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    let live = true;
    setError(null);
    api.get<Details>(`/items/${id}`).then((x) => live && setD(x), (e) => live && setError(e));
    return () => { live = false; };
  }, [id, stamp]);
  useEffect(() => { setTab("info"); setD(null); }, [id]);

  const tabs: Tab[] = d?.kind === "file" ? ["info", "activity", "versions"] : ["info", "activity"];
  return (
    <aside aria-label={t("details.label")} className="fixed inset-y-0 end-0 z-30 flex w-full flex-col overflow-y-auto bg-surface p-20 shadow-dialog md:w-380 lg:sticky lg:top-12 lg:z-auto lg:h-[calc(100dvh-24px)] lg:w-340 lg:shrink-0 lg:rounded-2xl lg:shadow-none">
      <div className="flex items-center justify-between">
        <h2 className="text-card">{t("details.title")}</h2>
        <IconButton icon="x" kind="ghost" label={t("details.close")} onClick={() => act.details(null)} />
      </div>
      {error ? <p className="mt-16 text-small text-bad">{error instanceof ApiError && error.status === 404 ? t("details.gone") : t("errors.other")}</p>
        : !d ? <div className="mt-16 flex flex-col gap-12"><Skeleton className="h-140 w-full" /><Skeleton className="h-20 w-2/3" /><Skeleton className="h-14 w-1/2" /></div>
        : (
          <>
            <div className={cx("mt-16 flex h-140 items-center justify-center rounded-lg", kindOf(d).art)}><FileIcon item={d} size={56} /></div>
            <h3 dir="auto" className="mt-14 break-words text-section">{d.name}</h3>
            <p className="text-small text-muted">{d.kind === "folder" ? t("details.folder") : t(`kinds.${kindOf(d).key}`)}</p>
            <div className="mt-14 flex flex-wrap gap-8">
              <Button icon="share-2" onClick={() => act.share(d)}>{d.role === "manager" || d.role === "owner" ? t("actions.share") : t("actions.whoHasAccess")}</Button>
            </div>
            {d.kind === "file" && (
              <div className="mt-8 flex flex-wrap gap-8">
                <Button kind="secondary" icon="download" onClick={() => act.download([d])}>{t("actions.download")}</Button>
                <Button kind="secondary" icon="star" onClick={() => { act.star([d], !d.favorite); setD({ ...d, favorite: !d.favorite }); }}>{d.favorite ? t("actions.unstar") : t("actions.star")}</Button>
              </div>
            )}
            <div role="tablist" aria-label={t("details.title")} className="mt-18 flex gap-4 border-b border-line">
              {tabs.map((x) => (
                <button key={x} type="button" role="tab" aria-selected={tab === x} onClick={() => setTab(x)}
                  className={cx("-mb-1 h-40 border-b-2 px-10 text-small", tab === x ? "border-ink font-medium" : "border-transparent text-muted hover:text-text")}>{t(`details.${x}`)}</button>
              ))}
            </div>
            <div role="tabpanel" className="pt-16">
              {tab === "info" && <Info d={d} />}
              {tab === "activity" && <Activity id={d.id} stamp={stamp} />}
              {tab === "versions" && <Versions d={d} stamp={stamp} />}
            </div>
          </>
        )}
    </aside>
  );
}

function Info({ d }: { d: Details }) {
  const { t, format } = useI18n();
  const where = d.path.length ? d.path : null;
  const top = topOf(d, useMe().id, t);
  return (
    <DataList rows={[
      [t("details.owner"), d.owner.name || t("browser.formerMember")],
      [t("details.place"), (
        <Link to={d.path.length ? `/folders/${d.path.at(-1)!.id}` : top.to} className="text-violet hover:underline">
          <bdi>{[top.label, ...(where ?? []).map((p) => p.name)].join(" / ")}</bdi>
        </Link>
      )],
      ...(d.kind === "file" ? [[t("details.size"), format.bytes(d.size)] as [string, string]] : []),
      ...(d.children !== null ? [[t("details.contains"), t("details.items", { count: d.children, n: d.children })] as [string, string]] : []),
      [t("details.created"), format.dateTime(d.createdAt)],
      [t("details.changed"), `${format.dateTime(d.modifiedAt)}${d.modifiedBy.name ? ` \u00b7 ${d.modifiedBy.name}` : ""}`],
      [t("details.access"), t(`roles.${d.role}`)],
    ]} />
  );
}

function Activity({ id, stamp }: { id: string; stamp?: string }) {
  const { t, format } = useI18n();
  const [events, setEvents] = useState<Event[] | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    api.get<{ items: Event[] }>(`/items/${id}/activity`).then((x) => live && setEvents(x.items), () => live && setFailed(true));
    return () => { live = false; };
  }, [id, stamp]);
  if (failed) return <p className="text-small text-bad">{t("errors.other")}</p>;
  if (!events) return <Spinner />;
  if (!events.length) return <p className="text-small text-muted">{t("details.noActivity")}</p>;
  return (
    <ol className="flex flex-col gap-14">
      {events.map((e) => (
        <li key={e.id} className="flex gap-10">
          <Avatar name={e.actor.name || "?"} size={32} />
          <div className="min-w-0 text-small">
            <p><bdi className="font-medium">{e.actor.name || t("activity.system")}</bdi> {t(`activity.${e.action}`)}</p>
            <p className="text-caption text-muted">{format.dateTime(e.at)}</p>
          </div>
        </li>
      ))}
    </ol>
  );
}

function Versions({ d, stamp }: { d: Details; stamp?: string }) {
  const { t, format } = useI18n();
  const me = useMe();
  const fail = useFail();
  const toast = useToast();
  const [list, setList] = useState<Version[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [asking, setAsking] = useState<{ v: Version; remove: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const edits = d.role === "editor" || d.role === "manager" || d.role === "owner";
  const manages = d.role === "manager" || d.role === "owner";
  useEffect(() => {
    let live = true;
    api.get<{ items: Version[] }>(`/items/${d.id}/versions`).then((x) => live && setList(x.items), () => live && setFailed(true));
    return () => { live = false; };
  }, [d.id, stamp]);
  if (failed) return <p className="text-small text-bad">{t("errors.other")}</p>;
  if (!list) return <Spinner />;
  const newest = Math.max(...list.map((v) => v.n));
  const current = list.find((v) => v.current);
  const change = async () => {
    if (!asking) return;
    setBusy(true);
    try {
      const path = `/items/${d.id}/versions/${asking.v.id}`;
      setList((asking.remove ? await api.delete<{ items: Version[] }>(path) : await api.post<{ items: Version[] }>(`${path}/restore`)).items);
      toast({ text: t(asking.remove ? "versions.removed" : "versions.restored", { n: asking.v.n }) });
    } catch (err) { fail(err); }
    setBusy(false);
    setAsking(null);
  };
  return (
    <div className="flex flex-col gap-12">
      <p className="text-small text-muted">{t("versions.summary", { count: list.length, n: list.length, size: format.bytes(list.reduce((a, v) => a + v.size, 0)) })}</p>
      {edits && (
        <>
          <Button kind="secondary" icon="upload" onClick={() => input.current?.click()}>{t("versions.upload")}</Button>
          <input ref={input} type="file" hidden onChange={(e) => {
            const file = e.target.files?.[0];
            e.target.value = "";
            if (file) uploads.add([{ file, folderId: null, folderName: d.name, replaceId: d.id }]);
          }} />
        </>
      )}
      <ol className="flex flex-col gap-10">
        {list.map((v) => (
          <li key={v.id} className={cx("rounded-lg border p-12", v.current ? "border-violet bg-lav-soft" : "border-line")}>
            <div className="flex items-center gap-10">
              <Avatar name={v.author.name || "?"} size={36} />
              <div className="min-w-0 flex-1 text-small">
                <p className="font-medium">{t("details.version", { n: v.n })}</p>
                <p className="text-caption text-muted">{format.dateTime(v.createdAt)} · <bdi>{v.author.name || t("browser.formerMember")}</bdi></p>
              </div>
              {v.current ? <span className="rounded-pill bg-ink px-10 py-4 text-caption text-surface">{t("details.current")}</span>
                : <span className="text-caption text-muted">{format.bytes(v.size)}</span>}
            </div>
            {!v.current && (
              <div className="mt-8 flex items-center gap-4">
                {edits && <Button kind="ghost" icon="rotate-ccw" onClick={() => setAsking({ v, remove: false })}>{t("versions.restore")}</Button>}
                <span className="flex-1" />
                <a href={contentURL(d.id, v.id)} download className="touch-target inline-flex size-36 items-center justify-center rounded-pill hover:bg-subtle" aria-label={t("details.downloadVersion", { n: v.n, name: d.name })} title={t("details.downloadVersion", { n: v.n, name: d.name })}>
                  <Icon name="download" size={18} />
                </a>
                {manages && <IconButton icon="trash-2" kind="ghost" label={t("versions.removeLabel", { n: v.n })} onClick={() => setAsking({ v, remove: true })} />}
              </div>
            )}
          </li>
        ))}
      </ol>
      <p className="text-caption text-muted">{t("versions.kept", { days: me.limits.versionDays, count: me.limits.versionsKept, n: me.limits.versionsKept })}</p>
      {asking && (asking.remove
        ? <Dialog tone="bad" icon="trash-2" width={440} title={t("versions.removeTitle", { n: asking.v.n })} description={t("versions.removeHint")}
            onClose={() => setAsking(null)} onSubmit={() => void change()}
            footer={<><Button kind="secondary" onClick={() => setAsking(null)}>{t("dialogs.cancel")}</Button><Button type="submit" kind="danger" loading={busy}>{t("versions.remove")}</Button></>} />
        : <Dialog width={440} title={t("versions.restoreTitle", { n: asking.v.n })} description={t("versions.restoreHint", { next: newest + 1, current: current?.n ?? newest })}
            onClose={() => setAsking(null)} onSubmit={() => void change()}
            footer={<><Button kind="secondary" onClick={() => setAsking(null)}>{t("dialogs.cancel")}</Button><Button type="submit" icon="rotate-ccw" loading={busy}>{t("versions.restore")}</Button></>} />)}
    </div>
  );
}
