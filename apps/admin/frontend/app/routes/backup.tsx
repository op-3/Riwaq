import empty from "@riwaq/assets/illustrations/empty-list.svg";
import { useState } from "react";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, ButtonLink, Card, IconButton, IconTile, Progress, StateMessage, cx } from "@riwaq/ui";
import { BackUpNow, BackupNotices, BackupState, BackupTop, copyState, useBackupMay } from "../components/backup-parts";
import { NoAgent, Stale, steady, useAgentNames, useRefresh } from "../components/monitoring-parts";
import { api, type BackupsView, type Operation } from "../lib/api";
import type { Route } from "./+types/backup";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return steady("backup-overview", async () => {
    const view = await api.get<BackupsView>("/backups", undefined, request.signal);
    const ops = view.agent.state === "connected" ? (await api.get<{ items: Operation[] }>("/agent/operations", { kind: "backup", limit: 100 }, request.signal)).items : [];
    return { view, ops };
  }, request.signal);
}

const dayKey = (v: string | Date, zone: string) => new Intl.DateTimeFormat("en-CA", { timeZone: zone, year: "numeric", month: "2-digit", day: "2-digit" }).format(new Date(v));
const DOT = { ok: "bg-ok-dot", warn: "bg-warn-dot", bad: "bg-bad-dot" } as const;

export default function BackupOverview({ loaderData: { data: { view: v, ops }, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const may = useBackupMay();
  const names = useAgentNames();
  const [asking, setAsking] = useState(false);
  useRefresh(v.running ? 3000 : 30_000);
  const zone = v.settings?.timeZone || "UTC";
  const second = Boolean(v.settings?.second);
  const ready = v.agent.state === "connected" && !v.running;
  const last = v.backups[0];
  const lastFailed = ops.find((o) => o.kind === "backup.create" && o.state === "failed");
  const lastSecondFailed = last && second && last.copies?.second?.state === "failed" ? last.copies.second : null;

  // What each day of the month shows: the worst of that day's backups, and a failed backup operation as failed.
  const days = new Map<string, "ok" | "warn" | "bad">();
  const worse = (k: string, s: "ok" | "warn" | "bad") => { const c = days.get(k); if (!c || s === "bad" || (s === "warn" && c === "ok")) days.set(k, s); };
  for (const b of v.backups) worse(dayKey(b.created, zone), copyState(b, second).tone as "ok" | "warn" | "bad");
  for (const o of ops) if (o.kind === "backup.create" && o.state === "failed") worse(dayKey(o.createdAt, zone), "bad");

  const actions = ready && (
    <span className="flex gap-10">
      {may("change") && may("delete") && v.backups.length > 0 && <ButtonLink kind="secondary" icon="rotate-ccw" to="/backup/restore">{t("backup.restore")}</ButtonLink>}
      {may("create") && <Button icon="archive" onClick={() => setAsking(true)}>{t("backup.now")}</Button>}
    </span>
  );
  return (
    <>
      <title>{`${t("backup.title")} · Riwaq Admin`}</title>
      <BackupTop actions={actions} />
      <Stale stale={stale} />
      <div className="flex flex-col gap-16">
        <BackupNotices v={v} />
        {v.running && <Alert tone="info" title={names.operation(v.running)} action={<Link className="text-small font-medium text-violet" to={`/backup/operations/${v.running.id}`}>{t("backup.follow")}</Link>} />}
        {v.agent.state !== "connected" ? <Card><NoAgent agent={v.agent} /></Card> : (
          <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1.8fr)_minmax(0,1fr)]">
            <Month days={days} zone={zone} />
            <div className="flex flex-col gap-16">
              {last ? (
                <section className="rounded-lg bg-lav p-24">
                  <p className="text-small">{t("backup.last")}</p>
                  <p className="mt-6 text-page">{format.dateTime(last.created)}</p>
                  <p className="mt-4 text-small">{t("backup.lastSize", { size: format.bytes(last.size), took: names.took(last.created, last.ended) })}</p>
                  <div className="mt-12 flex items-center gap-12"><BackupState b={last} second={second} /><Link to={`/backup/${last.id}`} className="text-small font-medium text-violet">{t("backup.details")}</Link></div>
                </section>
              ) : (
                <Card><StateMessage art={empty} title={t("backup.none")}>{t("backup.noneHint")}</StateMessage></Card>
              )}
              <Card title={t("backup.where")}>
                <ul className="flex flex-col gap-18">
                  {v.destinations.map((d) => {
                    const used = d.space ? (1 - d.space.free / d.space.total) * 100 : 0;
                    return (
                      <li key={d.id}>
                        <div className="flex items-center gap-12">
                          <IconTile icon={d.id === "local" ? "server" : "hard-drive"} size={40} />
                          <div className="min-w-0">
                            <p className="text-small font-medium">{t(`backup.destinations.${d.id}`)}</p>
                            <p className="text-small text-muted">{d.ready ? t("backup.count", { count: d.count }) : t(`backup.reasons.${d.reason ?? "missing"}`)}</p>
                          </div>
                        </div>
                        {d.space && <Progress className="mt-10" value={used} label={t("backup.spaceUsed")} />}
                      </li>
                    );
                  })}
                </ul>
              </Card>
              {lastFailed && (!last || lastFailed.createdAt > last.created) && (
                <Alert tone="bad" title={t("backup.lastFailed")} action={<Link className="text-small font-medium" to={`/backup/operations/${lastFailed.id}`}>{t("backup.why")}</Link>}>
                  {lastFailed.failure ? names.failure(lastFailed.failure) : null}
                </Alert>
              )}
              {lastSecondFailed && (
                <Alert tone="warn" title={t("backup.secondFailed")} action={<Link className="text-small font-medium" to="/backup/settings">{t("backup.fix")}</Link>}>
                  <bdi>{lastSecondFailed.detail}</bdi>
                </Alert>
              )}
            </div>
          </div>
        )}
      </div>
      {asking && <BackUpNow onClose={() => setAsking(false)} />}
    </>
  );
}

/** One month, Sunday first as in the design, with a dot for each day that had backups. */
function Month({ days, zone }: { days: Map<string, "ok" | "warn" | "bad">; zone: string }) {
  const { t, lang } = useI18n();
  const today = dayKey(new Date(), zone);
  const [y0, m0] = today.split("-").map(Number) as [number, number];
  const [shown, setShown] = useState({ y: y0, m: m0 });
  const first = new Date(Date.UTC(shown.y, shown.m - 1, 1));
  const count = new Date(Date.UTC(shown.y, shown.m, 0)).getUTCDate();
  const lead = first.getUTCDay();
  const move = (by: number) => setShown(({ y, m }) => { const d = new Date(Date.UTC(y, m - 1 + by, 1)); return { y: d.getUTCFullYear(), m: d.getUTCMonth() + 1 }; });
  const title = new Intl.DateTimeFormat(lang === "ar" ? "ar-SA-u-nu-latn-ca-gregory" : "en-GB", { month: "long", year: "numeric", timeZone: "UTC" }).format(first);
  const weekday = (i: number) => new Intl.DateTimeFormat(lang === "ar" ? "ar-SA-u-ca-gregory" : "en-GB", { weekday: "short", timeZone: "UTC" }).format(new Date(Date.UTC(2026, 0, 4 + i)));
  const later = shown.y > y0 || (shown.y === y0 && shown.m >= m0);
  return (
    <Card>
      <div className="mb-16 flex items-center justify-between">
        <h2 className="text-section">{title}</h2>
        <span className="flex gap-6">
          <IconButton icon="chevron-left" kind="ghost" label={t("backup.earlierMonth")} onClick={() => move(-1)} />
          <IconButton icon="chevron-right" kind="ghost" label={t("backup.laterMonth")} disabled={later} onClick={() => move(1)} />
        </span>
      </div>
      <div className="grid grid-cols-7 gap-8 text-center text-small">
        {Array.from({ length: 7 }, (_, i) => <span key={`w${i}`} className="pb-6 text-muted">{weekday(i)}</span>)}
        {Array.from({ length: lead }, (_, i) => <span key={`b${i}`} />)}
        {Array.from({ length: count }, (_, i) => {
          const key = `${shown.y}-${String(shown.m).padStart(2, "0")}-${String(i + 1).padStart(2, "0")}`;
          const s = days.get(key), isToday = key === today;
          return (
            <span key={key} className={cx("flex h-64 flex-col items-center justify-center gap-6 rounded-md", isToday ? "bg-ink text-on-dark" : s ? "bg-canvas font-medium" : key > today ? "text-faint" : "text-muted")}>
              {i + 1}
              {s ? <span aria-label={t(`backup.legend.${s}`)} className={cx("size-8 rounded-pill", DOT[s])} /> : <span className="size-8" />}
            </span>
          );
        })}
      </div>
      <ul className="mt-20 flex flex-wrap gap-20 text-small">
        {(["ok", "warn", "bad"] as const).map((s) => <li key={s} className="flex items-center gap-8"><span aria-hidden className={cx("size-8 rounded-pill", DOT[s])} />{t(`backup.legend.${s}`)}</li>)}
      </ul>
    </Card>
  );
}
