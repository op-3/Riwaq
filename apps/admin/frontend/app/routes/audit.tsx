import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useState } from "react";
import { useSearchParams } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Badge, Button, DataList, Dialog, Drawer, Field, FilterSelect, Icon, Select, StateMessage, Table, TwoLine, type Tone } from "@riwaq/ui";
import { MonitoringTop } from "../components/monitoring-parts";
import { Search } from "../components/people-parts";
import { useActionName } from "../lib/action-name";
import { api, download, type AuditEvent } from "../lib/api";
import { changes } from "../lib/changes";
import { messages } from "../messages";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/audit";

// Every action that has a name can be filtered by. The key is the action with its first dot written as an underscore.
const ACTIONS = Object.keys((messages.en.audit as { actions: Record<string, string> }).actions).map((k) => k.replace("_", ".")).sort();
const TONE: Record<AuditEvent["outcome"], Tone> = { ok: "ok", denied: "bad", failed: "warn" };
const DAYS = ["1", "7", "30", "90"];
const KEEP = [0, 90, 180, 365, 730, 1095, 1825, 3650]; // days; 0 keeps everything
const since = (days: number) => (days ? new Date(Date.now() - days * 86_400_000).toISOString() : undefined);

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const q = new URL(request.url).searchParams;
  const [page, keep] = await Promise.all([
    api.get<{ items: AuditEvent[]; nextCursor: string | null }>("/audit", {
      search: q.get("search"), action: q.get("action"), outcome: q.get("outcome"), cursor: q.get("cursor"), pageSize: 50, since: since(Number(q.get("days"))),
    }, request.signal),
    // Someone who sees only their department's records is not told how long all records are kept.
    api.get<{ days: number }>("/audit/keep", undefined, request.signal).catch(() => null),
  ]);
  return { ...page, keep };
}

export default function Audit({ loaderData: { items, nextCursor, keep } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const [params, setParams] = useSearchParams();
  const [open, setOpen] = useState<AuditEvent | null>(null);
  const filter = (key: string, value: string) =>
    setParams((prev) => { const next = new URLSearchParams(prev); if (value) next.set(key, value); else next.delete(key); if (key !== "cursor") next.delete("cursor"); return next; }, { replace: key === "search" });
  const action = useActionName();
  const can = useCan();
  const { busy, run } = useAction();
  const [keeping, setKeeping] = useState(false);
  const exportNow = () => run(() => download("/audit/export", {
    search: params.get("search"), action: params.get("action"), outcome: params.get("outcome"), since: since(Number(params.get("days"))),
  }), t("audit.exported"));

  return (
    <>
      <title>{`${t("audit.title")} · Riwaq Admin`}</title>
      <MonitoringTop />
      <div className="mb-16 flex flex-wrap justify-end gap-8">
        {keep && can("audit", "change") && <Button kind="secondary" icon="clock" onClick={() => setKeeping(true)}>{t("audit.keep")}</Button>}
        <Button kind="secondary" icon="download" loading={busy} onClick={exportNow}>{t("audit.export")}</Button>
      </div>
      <div className="mb-18 flex flex-wrap gap-8">
        <Search label={t("audit.search")} value={params.get("search") ?? ""} onChange={(v) => filter("search", v)} />
        <FilterSelect label={t("audit.event")} value={params.get("action") ?? ""} onChange={(v) => filter("action", v)} options={[{ value: "", label: t("people.all") }, ...ACTIONS.map((a) => ({ value: a, label: action(a) }))]} />
        <FilterSelect label={t("audit.outcome")} value={params.get("outcome") ?? ""} onChange={(v) => filter("outcome", v)} options={[{ value: "", label: t("people.all") }, ...["ok", "denied", "failed"].map((o) => ({ value: o, label: t(`audit.outcomes.${o}`) }))]} />
        <FilterSelect label={t("audit.period")} value={params.get("days") ?? ""} onChange={(v) => filter("days", v)} options={[{ value: "", label: t("people.all") }, ...DAYS.map((d) => ({ value: d, label: t("audit.days", { count: Number(d) }) }))]} />
      </div>
      <Table label={t("audit.title")} rows={items} rowKey={(e) => e.id}
        empty={<StateMessage art={noResults} title={t("audit.none")} actions={<Button onClick={() => setParams({})}>{t("people.clear")}</Button>} />}
        columns={[
          { key: "who", header: t("audit.who"), secondary: true, cell: (e) => <TwoLine title={e.actorName} lead={<Avatar name={e.actorName} size={34} />} /> },
          { key: "what", header: t("audit.what"), className: "max-md:w-full", cell: (e) => <button type="button" onClick={() => setOpen(e)} className="rounded-xs text-start font-medium hover:underline">{action(e.action)}<span className="block text-caption font-normal text-muted md:hidden"><bdi>{e.actorName}</bdi></span></button> },
          { key: "target", header: t("audit.target"), secondary: true, cell: (e) => <bdi>{e.resourceName}</bdi> },
          { key: "outcome", header: t("audit.outcome"), cell: (e) => <Badge tone={TONE[e.outcome]}>{t(`audit.outcomes.${e.outcome}`)}</Badge> },
          { key: "time", header: t("audit.time"), secondary: true, cell: (e) => <span className="whitespace-nowrap text-muted">{format.dateTime(e.at)}</span> },
        ]} />
      <div className="mt-16 flex flex-wrap items-center justify-between gap-12 text-small text-muted">
        <p className="flex items-center gap-8"><Icon name="shield-check" size={16} className="text-violet" />{t("audit.permanent")}{keep && ` ${keep.days ? t("audit.keptFor", { count: keep.days }) : t("audit.keptAlways")}`}</p>
        <div className="flex gap-8">
          {params.has("cursor") && <Button kind="secondary" onClick={() => filter("cursor", "")}>{t("audit.newest")}</Button>}
          {nextCursor && <Button kind="secondary" onClick={() => filter("cursor", nextCursor)}>{t("audit.older")}</Button>}
        </div>
      </div>
      {open && <Details event={open} title={action(open.action)} onClose={() => setOpen(null)} />}
      {keeping && keep && <Keep days={keep.days} onClose={() => setKeeping(false)} />}
    </>
  );
}

function Keep({ days, onClose }: { days: number; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure, fieldError } = useAction("inline");
  const [value, setValue] = useState(days);
  const submit = async () => { if (await run(() => api.put("/audit/keep", { days: value }), t("audit.keepSaved"))) onClose(); };
  const options = [...new Set([...KEEP, days])].sort((a, b) => a - b);
  return (
    <Dialog icon="clock" title={t("audit.keepTitle")} description={t("audit.keepAbout")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy} disabled={value === days}>{t("shell.save")}</Button></>}>
      {failure}
      <Field label={t("audit.keepFor")} error={fieldError("days")} hint={value !== 0 && (days === 0 || value < days) ? t("audit.keepWarning") : undefined}>
        <Select value={String(value)} onChange={(e) => setValue(Number(e.target.value))}
          options={options.map((d) => ({ value: String(d), label: d === 0 ? t("audit.keepAlways") : d % 365 === 0 ? t("audit.years", { count: d / 365 }) : t("audit.keepDays", { count: d }) }))} />
      </Field>
    </Dialog>
  );
}

/** A restore that the log lost with the restore itself, written again from the Agent's record of it. */
function Restored({ context: c }: { context: Record<string, unknown> }) {
  const { t, format } = useI18n();
  const by = (c.requestedBy ?? {}) as { name?: string };
  const safety = typeof c.safetyBackup === "string" ? c.safetyBackup : "";
  return (
    <p className="rounded-md bg-canvas p-12 text-small">
      {t("audit.restored", { name: by.name || "–", when: typeof c.endedAt === "string" ? format.dateTime(c.endedAt) : "–" })}{" "}
      {safety ? <>{t("audit.restoredGap")} <bdi className="font-medium">{safety}</bdi>.</> : t("audit.restoredNoSafety")}
    </p>
  );
}

export function Details({ event: e, title, onClose }: { event: AuditEvent; title: string; onClose: () => void }) {
  const { t, format } = useI18n();
  const rows = changes(e.before, e.after);
  const reason = typeof e.context.reason === "string" ? e.context.reason : "";
  const label = (k: string) => { const key = `audit.fields.${k}`, text = t(key); return text === key ? k : text; };
  const show = (v: string | null) => (v === "true" ? t("audit.on") : v === "false" ? t("audit.off") : v);
  return (
    <Drawer title={title} description={format.dateTime(e.at)} onClose={onClose} footer={<Button onClick={onClose}>{t("audit.close")}</Button>}>
      <TwoLine title={e.actorName} lead={<Avatar name={e.actorName} size={34} />} />
      <DataList rows={[
        [t("audit.target"), e.resourceName || "–"], [t("audit.address"), e.ip ?? "–"],
        [t("audit.outcome"), <Badge tone={TONE[e.outcome]}>{t(`audit.outcomes.${e.outcome}`)}</Badge>], [t("audit.id"), <span className="text-caption">{e.id}</span>],
      ]} />
      {rows.length > 0 && (
        <section>
          <h3 className="mb-12 text-card">{t("audit.changed")}</h3>
          <div className="overflow-x-auto rounded-md ring-1 ring-inset ring-line">
            <table className="w-full text-small">
              <thead><tr className="h-38 bg-subtle text-muted">{["setting", "before", "after"].map((h) => <th key={h} scope="col" className="px-14 text-start font-normal">{t(`audit.${h}`)}</th>)}</tr></thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.key} className="align-top">
                    <th scope="row" className="px-14 py-10 text-start font-normal">{label(r.key)}</th>
                    <td className="px-14 py-10">{r.before !== null && <bdi className="rounded-xs bg-bad-bg px-6 py-2 break-all text-bad">{show(r.before)}</bdi>}</td>
                    <td className="px-14 py-10">{r.after !== null && <bdi className="rounded-xs bg-ok-bg px-6 py-2 break-all text-ok">{show(r.after)}</bdi>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}
      {e.action === "backup.restored" && <Restored context={e.context} />}
      {reason && <div><h3 className="mb-6 text-small text-muted">{t("audit.reason")}</h3><p className="rounded-md bg-canvas p-12 text-small"><bdi>{reason}</bdi></p></div>}
    </Drawer>
  );
}
