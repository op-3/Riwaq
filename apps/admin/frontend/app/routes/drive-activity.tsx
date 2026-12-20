import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useState } from "react";
import { useSearchParams } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, FilterSelect, StateMessage, Table, TwoLine } from "@riwaq/ui";
import { DriveTop } from "../components/drive-parts";
import { Search } from "../components/people-parts";
import { useActionName } from "../lib/action-name";
import { api, download, type AuditEvent } from "../lib/api";
import { messages } from "../messages";
import { useAction } from "../lib/use-action";
import { Details } from "./audit";
import type { Route } from "./+types/drive-activity";

// Drive's events, named in the audit messages; the key is the action with its first dot written as an underscore.
const ACTIONS = Object.keys((messages.en.audit as { actions: Record<string, string> }).actions).filter((k) => k.startsWith("drive_")).map((k) => k.replace("_", ".")).sort();
const DAYS = ["1", "7", "30", "90"];
const since = (days: number) => (days ? new Date(Date.now() - days * 86_400_000).toISOString() : undefined);

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const q = new URL(request.url).searchParams;
  return api.get<{ items: AuditEvent[]; nextCursor: string | null }>("/audit", {
    app: "drive", search: q.get("search"), action: q.get("action"), cursor: q.get("cursor"), pageSize: 50, since: since(Number(q.get("days"))),
  }, request.signal);
}

export default function DriveActivity({ loaderData: { items, nextCursor } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const [params, setParams] = useSearchParams();
  const [open, setOpen] = useState<AuditEvent | null>(null);
  const action = useActionName();
  const { busy, run } = useAction();
  const filter = (key: string, value: string) =>
    setParams((prev) => { const next = new URLSearchParams(prev); if (value) next.set(key, value); else next.delete(key); if (key !== "cursor") next.delete("cursor"); return next; }, { replace: key === "search" });
  const exportNow = () => run(() => download("/audit/export", { app: "drive", search: params.get("search"), action: params.get("action"), since: since(Number(params.get("days"))) }), t("audit.exported"));
  const where = (e: AuditEvent) => (typeof e.context.driveName === "string" ? e.context.driveName : e.context.spaceKind === "personal" ? t("drive.personal") : "");
  return (
    <>
      <title>{`${t("drive.tabs.activity")} · Riwaq Admin`}</title>
      <DriveTop actions={<Button kind="secondary" icon="download" loading={busy} onClick={exportNow}>{t("audit.export")}</Button>} />
      <div className="mb-18 flex flex-wrap gap-8">
        <Search label={t("drive.search")} value={params.get("search") ?? ""} onChange={(v) => filter("search", v)} />
        <FilterSelect label={t("audit.event")} value={params.get("action") ?? ""} onChange={(v) => filter("action", v)} options={[{ value: "", label: t("drive.allEvents") }, ...ACTIONS.map((a) => ({ value: a, label: action(a) }))]} />
        <FilterSelect label={t("audit.period")} value={params.get("days") ?? ""} onChange={(v) => filter("days", v)} options={[{ value: "", label: t("people.all") }, ...DAYS.map((d) => ({ value: d, label: t("audit.days", { count: Number(d) }) }))]} />
      </div>
      <Table label={t("drive.tabs.activity")} rows={items} rowKey={(e) => e.id}
        empty={<StateMessage art={noResults} title={t("drive.none")} actions={params.size > 0 && <Button onClick={() => setParams({})}>{t("people.clear")}</Button>} />}
        columns={[
          { key: "what", header: t("audit.event"), className: "max-md:w-full", cell: (e) => (
            <button type="button" onClick={() => setOpen(e)} className="rounded-xs text-start hover:underline">
              <span className="block font-medium">{action(e.action)}</span><span className="block text-caption text-muted"><bdi>{e.resourceName}</bdi></span>
            </button>
          ) },
          { key: "who", header: t("audit.who"), secondary: true, cell: (e) => (e.actorName ? <TwoLine title={e.actorName} lead={<Avatar name={e.actorName} size={34} />} /> : <span className="text-muted">–</span>) },
          { key: "where", header: t("drive.where"), secondary: true, cell: (e) => <bdi>{where(e) || "–"}</bdi> },
          { key: "time", header: t("audit.time"), secondary: true, cell: (e) => <span className="whitespace-nowrap text-muted">{format.dateTime(e.at)}</span> },
        ]} />
      <div className="mt-16 flex justify-end gap-8">
        {params.has("cursor") && <Button kind="secondary" onClick={() => filter("cursor", "")}>{t("audit.newest")}</Button>}
        {nextCursor && <Button kind="secondary" onClick={() => filter("cursor", nextCursor)}>{t("audit.older")}</Button>}
      </div>
      {open && <Details event={open} title={action(open.action)} onClose={() => setOpen(null)} />}
    </>
  );
}
