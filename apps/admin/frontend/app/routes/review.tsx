import { useState } from "react";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Avatar, Badge, Button, Card, Dialog, Field, IconTile, PageTitle, Progress, Table, TextInput, TwoLine, type Tone } from "@riwaq/ui";
import { Header } from "../components/header";
import { PeopleTabs, useNames } from "../components/people-parts";
import { api, type Department, type ReviewItem, type ReviewState } from "../lib/api";
import { saveCsv } from "../lib/csv";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/review";

const SUGGESTION_TONE: Record<ReviewItem["suggestion"], Tone> = { keep: "ok", remove_inactive: "bad", remove_unused: "bad" };
const day = (offset: number) => new Date(Date.now() + offset * 86_400_000).toISOString().slice(0, 10);

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const [state, departments] = await Promise.all([
    api.get<ReviewState>("/reviews/current", undefined, request.signal),
    api.get<Page<Department>>("/departments", undefined, request.signal).catch(() => ({ items: [] as Department[] })),
  ]);
  return { state, departments: departments.items };
}

export default function Review({ loaderData: { state, departments } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useNames();
  const may = useCan()("roles", "change");
  const { busy, run } = useAction();
  const [finishing, setFinishing] = useState(false);
  const { open, last } = state;
  // A day has no time: noon keeps it on the same day in every time zone the page may be read in.
  const dayText = (d: string) => format.date(`${d}T12:00:00Z`);
  const department = (id: string | null) => { const d = departments.find((x) => x.id === id); return d ? names.department(d) : ""; };
  const about = (i: ReviewItem) => (i.groupId ? t("review.group") : i.holderStatus === "suspended" ? t("review.suspended") : i.holderStatus === "deleted" ? t("review.deleted") : department(i.holderDepartment));
  const role = (i: ReviewItem) => names.role({ key: i.roleKey, name: i.roleName });
  const used = (i: ReviewItem) => (!i.assigned ? t("review.gone") : i.lastUsedAt ? format.ago(i.lastUsedAt) : t("review.notUsed"));
  const decide = (i: ReviewItem, decision: "keep" | "remove") =>
    run(() => api.put(`/reviews/${open!.id}/items/${i.assignmentId}`, { decision: i.decision === decision ? null : decision }), "");
  const exportNow = () => open && saveCsv(`riwaq-permission-review-${open.due}.csv`, [
    [t("review.person"), t("review.about"), t("review.role"), t("review.limit"), t("review.lastUsed"), t("review.suggestion"), t("review.decision")],
    ...open.items.map((i) => [i.holder, about(i), role(i), department(i.departmentId), i.lastUsedAt ?? "", t(`review.suggestions.${i.suggestion}`), i.decision ? t(`review.${i.decision}`) : ""]),
  ]);
  const toRemove = open ? open.items.filter((i) => i.assigned && (i.decision === "remove" || (open.overdue && !i.decision))).length : 0;
  const undecided = open ? open.items.length - open.decided : 0;

  return (
    <>
      <title>{`${t("review.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("people.title")} /></Header>
      <PeopleTabs actions={open && <>
        <Button kind="secondary" icon="download" onClick={exportNow}>{t("audit.export")}</Button>
        {may && <Button onClick={() => setFinishing(true)}>{t("review.finish")}</Button>}
      </>} />

      {!open && <Start may={may} measuredSince={format.date(state.measuredSince)} />}
      {!open && last && (
        <Card title={t("review.lastTitle")} className="mt-16">
          <p className="text-small text-muted">{t("review.lastAbout", { date: format.date(last.finishedAt), kept: last.kept, removed: last.removed })}
            {last.refused > 0 && ` ${t("review.lastRefused", { count: last.refused })}`}{!last.finishedBy && ` ${t("review.lastByRiwaq")}`}</p>
        </Card>
      )}

      {open && (
        <>
          <section className="mb-16 rounded-lg bg-lav p-20">
            <h2 className="text-section">{t("review.progress", { decided: open.decided, total: open.items.length })}</h2>
            <p className="mt-6 mb-14 text-small">{open.overdue ? t("review.overdue", { date: dayText(open.due) }) : t("review.due", { date: dayText(open.due) })}</p>
            <Progress tone="ink" label={t("review.progress", { decided: open.decided, total: open.items.length })} value={open.items.length ? (open.decided / open.items.length) * 100 : 100} className="bg-surface" />
          </section>
          <Table label={t("review.title")} rows={open.items} rowKey={(i) => i.assignmentId}
            columns={[
              { key: "person", header: t("review.person"), className: "max-md:w-full max-md:max-w-0", cell: (i) => (
                <TwoLine lead={i.groupId ? <IconTile icon="users" size={34} /> : <Avatar name={i.holder} size={34} />} title={<bdi>{i.holder}</bdi>}
                  sub={<><span className="md:hidden"><bdi>{role(i)}</bdi> · </span><bdi>{about(i)}</bdi></>} />) },
              { key: "role", header: t("review.role"), secondary: true, cell: (i) => <span><bdi>{role(i)}</bdi>{i.departmentId && <span className="block text-caption text-muted"><bdi>{department(i.departmentId)}</bdi></span>}</span> },
              { key: "used", header: t("review.lastUsed"), secondary: true, cell: (i) => <span className="whitespace-nowrap text-muted">{used(i)}</span> },
              { key: "suggestion", header: t("review.suggestion"), secondary: true, cell: (i) => <Badge tone={SUGGESTION_TONE[i.suggestion]}>{t(`review.suggestions.${i.suggestion}`)}</Badge> },
              { key: "decision", header: t("review.decision"), cell: (i) => (may ? (
                <span role="group" aria-label={t("review.decisionFor", { name: i.holder, role: role(i) })} className="flex gap-8">
                  <Button kind={i.decision === "keep" ? "primary" : "secondary"} aria-pressed={i.decision === "keep"} disabled={busy} onClick={() => decide(i, "keep")}>{t("review.keep")}</Button>
                  <Button kind={i.decision === "remove" ? "primary" : "secondary"} aria-pressed={i.decision === "remove"} disabled={busy} onClick={() => decide(i, "remove")}>{t("review.remove")}</Button>
                </span>
              ) : <span className="text-muted">{i.decision ? t(`review.${i.decision}`) : t("review.undecided")}</span>) },
            ]} />
          <p className="mt-16 text-small text-muted">{t("review.measured", { date: format.date(state.measuredSince) })}</p>
        </>
      )}
      {finishing && open && <Finish id={open.id} undecided={undecided} overdue={open.overdue} toRemove={toRemove} onClose={() => setFinishing(false)} />}
    </>
  );
}

function Start({ may, measuredSince }: { may: boolean; measuredSince: string }) {
  const { t } = useI18n();
  const { busy, run, fieldError, touch } = useAction();
  const [due, setDue] = useState(day(30));
  return (
    <Card title={t("review.startTitle")}>
      <div className="flex max-w-560 flex-col items-start gap-16">
        <p className="text-small text-muted">{t("review.startAbout")} {t("review.measured", { date: measuredSince })}</p>
        {may ? (
          <form className="flex flex-wrap items-end gap-12" onSubmit={(e) => { e.preventDefault(); void run(() => api.post("/reviews", { due }), t("review.started")); }}>
            <Field label={t("review.dueLabel")} error={fieldError("due")} hint={t("review.dueHint")}>
              <TextInput type="date" required value={due} min={day(7)} max={day(365)} onChange={(e) => { setDue(e.target.value); touch("due"); }} />
            </Field>
            <Button type="submit" loading={busy}>{t("review.start")}</Button>
          </form>
        ) : <Alert tone="info" title={t("review.none")} />}
      </div>
    </Card>
  );
}

function Finish({ id, undecided, overdue, toRemove, onClose }: { id: string; undecided: number; overdue: boolean; toRemove: number; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const blocked = undecided > 0 && !overdue;
  const submit = async () => { if (await run(() => api.post(`/reviews/${id}/finish`), t("review.finished"))) onClose(); };
  return (
    <Dialog icon="list-checks" tone={blocked ? undefined : "warn"} title={t("review.finishTitle")} onClose={onClose} onSubmit={submit}
      description={blocked ? t("review.finishBlocked", { count: undecided }) : t("review.finishWarning", { count: toRemove })}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button>{!blocked && <Button kind={toRemove > 0 ? "danger" : "primary"} type="submit" loading={busy}>{t("review.finish")}</Button>}</>}>
      {failure}
    </Dialog>
  );
}
