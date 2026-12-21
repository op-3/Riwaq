import clockArt from "@riwaq/assets/illustrations/session-expired.svg";
import { Link, useLoaderData } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Icon, StateMessage } from "@riwaq/ui";
import { api, type Past } from "../lib/api";
import { clock, dayKey, longDay } from "../lib/time";

export async function clientLoader() {
  return { items: (await api.get<{ items: Past[] }>("/history", { limit: 100 })).items };
}

/** "1 h 10 min", "45 min". */
export function duration(t: (k: string, p?: Record<string, number>) => string, seconds: number) {
  const m = Math.max(1, Math.round(seconds / 60));
  return m < 60 ? t("meeting.min", { count: m }) : t("history.hoursMinutes", { h: Math.floor(m / 60), count: m % 60 });
}

export default function History() {
  const { items } = useLoaderData<typeof clientLoader>();
  const { t, lang } = useI18n();
  const days = new Map<string, Past[]>();
  for (const p of items) {
    const k = dayKey(new Date(p.started));
    days.set(k, [...(days.get(k) ?? []), p]);
  }
  return (
    <div className="mx-auto flex max-w-[1104px] flex-col gap-16">
      <h1 className="text-page">{t("history.title")}</h1>
      {items.length === 0 ? (
        <StateMessage art={clockArt} title={t("history.none")}>{t("history.noneHint")}</StateMessage>
      ) : (
        [...days].map(([k, list]) => (
          <section key={k} aria-labelledby={`h-${k}`} className="flex flex-col gap-8">
            <h2 id={`h-${k}`} className="mt-4 text-small font-medium text-muted">{longDay(lang, new Date(list[0]!.started))}</h2>
            {list.map((p) => {
              const started = new Date(p.started);
              const secs = p.ended ? (new Date(p.ended).getTime() - started.getTime()) / 1000 : 0;
              return (
                <Link key={p.sessionId} to={`/history/${p.sessionId}`} className="flex items-center gap-16 rounded-lg bg-surface px-20 py-14 hover:bg-subtle">
                  <div className="w-64 shrink-0 border-e border-line pe-12 text-center">
                    <div className="text-body font-medium" dir="ltr">{clock(lang, started)}</div>
                    <div className="text-caption text-muted">{p.ended ? duration(t, secs) : t("history.running")}</div>
                  </div>
                  <div className="min-w-0 flex-1">
                    <h3 className="flex items-center gap-8 text-body font-medium"><bdi className="truncate">{p.title}</bdi>{p.e2ee && <Icon name="lock" size={14} label={t("meeting.encrypted")} />}</h3>
                    <p className="truncate text-small text-muted">
                      {t("history.peopleCame", { count: p.people })}{p.reason && p.reason !== "empty" && <> · {t(`history.reason_${p.reason}`)}</>}
                    </p>
                  </div>
                  <Icon name="chevron-right" size={18} className="text-muted" />
                </Link>
              );
            })}
          </section>
        ))
      )}
    </div>
  );
}
