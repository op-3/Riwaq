import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useNavigation, useSearchParams } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Badge, Button, FilterSelect, IconTile, PageTitle, Pagination, StateMessage, Table, TwoLine, type Tone } from "@riwaq/ui";
import { Header } from "../components/header";
import { Search } from "../components/people-parts";
import { SettingsTabs } from "../components/settings-parts";
import { api, type Delivery } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/settings-deliveries";

const PAGE_SIZE = 25;
const TONE: Record<Delivery["state"], Tone> = { sent: "ok", waiting: "warn", failed: "bad" };

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const q = new URL(request.url).searchParams;
  const page = Math.max(1, Number(q.get("page")) || 1);
  const list = await api.get<Page<Delivery>>("/settings/notifications/deliveries", { page, pageSize: PAGE_SIZE, search: q.get("search"), status: q.get("status"), days: q.get("days") ?? "7" }, request.signal);
  return { page, list };
}

export default function Deliveries({ loaderData: { page, list } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const change = useCan()("settings", "change");
  const loading = useNavigation().state === "loading";
  const { busy, run } = useAction();
  const [params, setParams] = useSearchParams();
  const filter = (key: string, value: string) =>
    setParams((prev) => { const next = new URLSearchParams(prev); if (value) next.set(key, value); else next.delete(key); if (key !== "page") next.delete("page"); return next; }, { replace: key === "search" });
  const note = (d: Delivery) => {
    const why = d.lastError ? t(`error.${d.lastError}`, { detail: "" }) : "";
    if (d.state === "waiting" && d.attempts > 0) return `${why} ${t("notices.attempt", { count: d.attempts, when: format.when(new Date(d.runAfter)) })}`;
    if (d.state === "failed") return `${why} ${t("notices.gaveUp", { count: d.attempts })}`;
    return "";
  };
  return (
    <>
      <title>{`${t("notices.history")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("notices.history")} parent={{ to: "/settings/notifications", label: t("notices.title") }} /></Header>
      <SettingsTabs />
      <div className="mb-18 flex flex-wrap gap-8">
        <Search label={t("notices.search")} value={params.get("search") ?? ""} onChange={(v) => filter("search", v)} />
        <FilterSelect label={t("notices.status")} value={params.get("status") ?? ""} onChange={(v) => filter("status", v)}
          options={[{ value: "", label: t("notices.allStatuses") }, ...(["sent", "waiting", "failed"] as const).map((s) => ({ value: s, label: t(`notices.states.${s}`) }))]} />
        <FilterSelect label={t("notices.period")} value={params.get("days") ?? "7"} onChange={(v) => filter("days", v === "7" ? "" : v)}
          options={(["1", "7", "30", "90"] as const).map((d) => ({ value: d, label: t(`notices.days.${d}`) }))} />
      </div>
      <Table label={t("notices.history")} rows={list.items} rowKey={(d) => d.id} loading={loading}
        empty={<StateMessage art={noResults} title={t("notices.noDeliveries")}>{t("notices.noDeliveriesHint")}</StateMessage>}
        columns={[
          { key: "message", header: t("notices.message"), className: "max-md:w-full max-md:max-w-0", cell: (d) => <TwoLine lead={<IconTile icon="mail" size={38} />} title={<bdi>{d.subject}</bdi>} sub={<><bdi className="md:hidden">{d.toAddress}</bdi><span className="max-md:hidden">{note(d)}</span></>} /> },
          { key: "to", header: t("notices.to"), secondary: true, cell: (d) => <bdi>{d.toAddress}</bdi> },
          { key: "status", header: t("notices.status"), cell: (d) => <Badge tone={TONE[d.state]}>{t(`notices.states.${d.state}`)}</Badge> },
          { key: "time", header: t("notices.time"), secondary: true, cell: (d) => <span className="whitespace-nowrap text-muted">{format.when(new Date(d.sentAt ?? d.createdAt))}</span> },
          { key: "again", header: "", cell: (d) => change && d.state === "failed" && (
            <Button kind="secondary" disabled={busy} onClick={() => void run(() => api.post(`/settings/notifications/deliveries/${d.id}/resend`, {}), t("notices.resent"))}>
              <span aria-hidden="true">{t("notices.resend")}</span><span className="sr-only">{t("notices.resendOne", { to: d.toAddress })}</span>
            </Button>) },
        ]} />
      <Pagination page={page} pageSize={PAGE_SIZE} total={list.total} summary={(from, to) => t("notices.range", { from, to, total: list.total })} onPage={(p) => filter("page", String(p))} />
      <p className="mt-16 text-small text-muted">{t("notices.sentMeans")}</p>
    </>
  );
}
