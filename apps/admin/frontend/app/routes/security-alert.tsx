import { useState } from "react";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Badge, Button, ButtonLink, Card, DataList, Dialog, PageTitle, TwoLine } from "@riwaq/ui";
import { Header } from "../components/header";
import { api, type AlertDetails } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import { LEVEL } from "./security-alerts";
import type { Route } from "./+types/security-alert";

const DOT: Record<string, string> = { ok: "bg-ok", wrong: "bg-warn", locked: "bg-bad", suspended: "bg-bad", interrupted: "bg-line-2" };

export function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  return api.get<AlertDetails>(`/security/alerts/${params.id}`, undefined, request.signal);
}

export default function SecurityAlert({ loaderData: a }: Route.ComponentProps) {
  const { t, format, lang } = useI18n();
  const can = useCan();
  const may = can("security", "change");
  const { busy, run } = useAction();
  const [blocking, setBlocking] = useState(false);
  const title = t(`alerts.kinds.${a.kind}`, { count: a.count });
  const department = lang === "ar" ? a.departmentAr : a.departmentEn;
  return (
    <>
      <title>{`${title} · Riwaq Admin`}</title>
      <Header><PageTitle title={title} parent={{ to: "/security/alerts", label: t("alerts.title") }} badge={<Badge tone={LEVEL[a.level]}>{t(`alerts.levels.${a.level}`)}</Badge>} /></Header>
      <div className="mb-18 flex flex-wrap items-center justify-end gap-8">
        {a.closedAt ? <p className="text-small text-muted">{t("alerts.closedOn", { date: format.dateTime(a.closedAt), name: a.closedByName || "Riwaq" })}</p> : may && (
          <>
            <Button kind="secondary" loading={busy} onClick={() => run(() => api.post(`/security/alerts/${a.id}/close`), t("alerts.closedNow"))}>{t("alerts.close")}</Button>
            {a.ip && !a.yourAddress && <Button icon="shield" onClick={() => setBlocking(true)}>{t("alerts.block")}</Button>}
          </>
        )}
      </div>
      <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,2.2fr)_minmax(0,1fr)]">
        <Card title={t("alerts.happened")}>
          {a.events.length === 0 ? <p className="text-small text-muted">{t("alerts.noEvents")}</p> : (
            <ol className="flex flex-col">
              {a.events.map((e, i) => (
                <li key={i} className="grid grid-cols-[auto_auto_1fr] items-start gap-x-14">
                  <time dateTime={e.at} className="w-64 pt-1 text-small text-muted">{format.time(e.at)}</time>
                  <span className="flex flex-col items-center self-stretch"><span className={`mt-6 size-10 shrink-0 rounded-full ${DOT[e.result] ?? "bg-line-2"}`} />{i < a.events.length - 1 && <span className="w-1 flex-1 bg-line" />}</span>
                  <span className="pb-18"><span className="block">{t(`alerts.event.${e.result}`)}</span><bdi className="block text-caption text-muted">{e.ip}</bdi></span>
                </li>
              ))}
            </ol>
          )}
        </Card>
        <div className="grid gap-16">
          <Card title={t("alerts.account")}>
            <TwoLine lead={<Avatar name={a.person} size={40} />} title={<bdi>{a.person}</bdi>} sub={<bdi>{department || (a.email === a.person ? "" : a.email)}</bdi>} />
            {a.locked && <p className="mt-12"><Badge tone="warn">{t("alerts.lockedDuring")}</Badge></p>}
            {can("people", "view") && <div className="mt-14"><ButtonLink kind="secondary" to={`/people/${a.userId}`}>{t("alerts.openPerson")}</ButtonLink></div>}
            <p className="mt-12 text-caption text-muted">{t("alerts.personHint")}</p>
          </Card>
          <Card title={t("alerts.address")}>
            <DataList rows={[
              [t("alerts.ip"), a.ip || t("alerts.unknown")],
              [t("alerts.seenBefore"), t(a.seenBefore ? "alerts.yes" : "alerts.no")],
            ]} />
            {a.yourAddress && <p className="mt-12 text-caption text-muted">{t("alerts.yours")}</p>}
            <p className="mt-12 text-caption text-muted">{t("alerts.noPlace")} <Link to="/security/networks" className="underline">{t("networks.title")}</Link></p>
          </Card>
        </div>
      </div>
      {blocking && <Block alert={a} onClose={() => setBlocking(false)} />}
    </>
  );
}

function Block({ alert: a, onClose }: { alert: AlertDetails; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const submit = async () => {
    if (await run(() => api.post("/security/networks", { kind: "blocked", name: t("alerts.blockNote", { name: a.person }), cidr: a.ip }), t("alerts.blocked", { address: a.ip }))) onClose();
  };
  return (
    <Dialog icon="shield" tone="warn" title={t("alerts.blockAsk", { address: a.ip })} description={t("alerts.blockAbout")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("alerts.block")}</Button></>}>
      {failure}
    </Dialog>
  );
}
