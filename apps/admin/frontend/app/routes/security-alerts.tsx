import { useSearchParams } from "react-router";
import { useI18n } from "@riwaq/i18n";
import confirmed from "@riwaq/assets/illustrations/confirmed.svg";
import { Avatar, Badge, ButtonLink, IconTile, Segmented, StateMessage, Table, TwoLine, type Tone } from "@riwaq/ui";
import { SecurityTop } from "../components/security-parts";
import { api, type Alert } from "../lib/api";
import type { Route } from "./+types/security-alerts";

export const LEVEL: Record<Alert["level"], Tone> = { high: "bad", medium: "warn", low: "neutral" };

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  const closed = new URL(request.url).searchParams.get("show") === "closed";
  return api.get<{ items: Alert[]; total: number }>("/security/alerts", { closed: closed ? "true" : null }, request.signal);
}

export default function SecurityAlerts({ loaderData: { items } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const [params, setParams] = useSearchParams();
  const closed = params.get("show") === "closed";
  return (
    <>
      <title>{`${t("alerts.title")} · Riwaq Admin`}</title>
      <SecurityTop actions={<Segmented label={t("alerts.show")} value={closed ? "closed" : "open"} onChange={(v) => setParams(v === "closed" ? { show: "closed" } : {})}
        options={[{ value: "open", label: t("alerts.open") }, { value: "closed", label: t("alerts.closed") }]} />} />
      <Table label={t("alerts.title")} rows={items} rowKey={(a) => a.id}
        empty={<StateMessage art={confirmed} title={t(closed ? "alerts.noneClosed" : "alerts.none")}>{!closed && t("alerts.noneAbout")}</StateMessage>}
        columns={[
          { key: "alert", header: t("alerts.alert"), className: "max-md:w-full max-md:max-w-0", cell: (a) => (
            <TwoLine lead={<IconTile icon="shield-alert" size={38} />} title={t(`alerts.kinds.${a.kind}`, { count: a.count })}
              sub={<><bdi className="max-md:hidden">{[a.ip, a.locked ? t("alerts.lockedShort") : ""].filter(Boolean).join(" · ")}</bdi><span className="md:hidden">{t(`alerts.levels.${a.level}`)} · <bdi>{a.person}</bdi></span></>} />) },
          { key: "level", header: t("alerts.level"), secondary: true, cell: (a) => <Badge tone={LEVEL[a.level]}>{t(`alerts.levels.${a.level}`)}</Badge> },
          { key: "person", header: t("alerts.person"), secondary: true, cell: (a) => <TwoLine lead={<Avatar name={a.person} size={34} />} title={<bdi>{a.person}</bdi>} /> },
          { key: "when", header: t("alerts.when"), secondary: true, cell: (a) => <span className="whitespace-nowrap text-muted">{format.when(a.lastAt)}</span> },
          { key: "go", header: "", cell: (a) => <ButtonLink kind="secondary" to={`/security/alerts/${a.id}`}><span aria-hidden="true">{t("alerts.review")}</span><span className="sr-only">{t("alerts.reviewOne", { name: a.person })}</span></ButtonLink> },
        ]} />
      <p className="mt-16 text-small text-muted">{t("alerts.about")}</p>
    </>
  );
}
