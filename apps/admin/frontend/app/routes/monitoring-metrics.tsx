import { useSearchParams } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, AreaChart, Card, Segmented } from "@riwaq/ui";
import { MonitoringTop, useRefresh } from "../components/monitoring-parts";
import { api, type MetricsHistory, type Point } from "../lib/api";
import type { Route } from "./+types/monitoring-metrics";

const RANGES = ["24h", "7d", "30d", "90d"] as const;
type Range = (typeof RANGES)[number];
const rangeOf = (v: string | null): Range => (RANGES as readonly string[]).includes(v ?? "") ? (v as Range) : "7d";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const range = rangeOf(new URL(request.url).searchParams.get("range"));
  return { range, m: await api.get<MetricsHistory>(`/monitoring/metrics?range=${range}`, undefined, request.signal) };
}

export default function MonitoringMetrics({ loaderData: { range, m } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const [, setParams] = useSearchParams();
  useRefresh(60_000);
  const last = (s: Point[]) => s.at(-1)?.value;
  const cpu = last(m.cpu), mem = last(m.memoryUsed), net = last(m.network);
  return (
    <>
      <title>{`${t("monitor.metrics")} · Riwaq Admin`}</title>
      <MonitoringTop actions={<Segmented label={t("monitor.period")} value={range} onChange={(v) => setParams({ range: v })} options={RANGES.map((r) => ({ value: r, label: t(`monitor.ranges.${r}`) }))} />} />
      {!m.available && <div className="mb-16"><Alert tone="info" title={t("monitor.noHistory")}>{t("monitor.noHistoryHint")}</Alert></div>}
      <div className="grid gap-16 lg:grid-cols-2">
        <Chart title={t("monitor.cpu")} value={cpu === undefined ? null : format.percent(cpu)} points={m.cpu} step={m.stepSeconds} max={1} />
        <Chart title={t("monitor.memory")} points={m.memoryUsed} step={m.stepSeconds} max={m.memoryTotal ?? undefined}
          value={mem === undefined ? null : m.memoryTotal ? t("monitor.memoryOf", { used: format.bytes(mem), total: format.bytes(m.memoryTotal) }) : format.bytes(mem)} />
        <Card title={t("monitor.diskIO")} action={<span className="text-small text-muted">{t("monitor.notMeasured")}</span>}>
          <p className="text-small text-muted">{t("monitor.diskIOHint")}</p>
        </Card>
        <Chart title={t("monitor.network")} value={net === undefined ? null : t("monitor.perSecond", { n: format.bytes(net) })} points={m.network} step={m.stepSeconds} />
      </div>
    </>
  );
}

function Chart({ title, value, points, step, max }: { title: string; value: string | null; points: Point[]; step: number; max?: number }) {
  const { t, format } = useI18n();
  return (
    <Card title={title} action={<span className="text-number-md"><bdi>{value ?? ""}</bdi></span>}>
      {points.length === 0 ? <p className="py-40 text-center text-small text-muted">{t("monitor.noData")}</p> : (
        <>
          <AreaChart label={title} stepMs={step * 1000} height={200} max={max} points={points.map((p) => ({ at: Date.parse(p.at), value: p.value }))} />
          <div className="mt-8 flex justify-between text-caption text-muted">
            <span>{format.date(points[0]!.at)}</span><span>{format.date(points.at(-1)!.at)}</span>
          </div>
        </>
      )}
    </Card>
  );
}
