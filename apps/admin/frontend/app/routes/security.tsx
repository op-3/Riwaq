import { useI18n } from "@riwaq/i18n";
import { ButtonLink, Card, Donut, Progress, StatTile } from "@riwaq/ui";
import { SecurityTop } from "../components/security-parts";
import { api, type SecurityOverview } from "../lib/api";
import { useCan } from "../lib/me";
import type { Route } from "./+types/security";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return api.get<SecurityOverview>("/security/overview", undefined, request.signal);
}

/** Where each recommendation is acted on, and the right that page needs. */
const WHERE: Record<string, { to: string; area: string }> = {
  two_step: { to: "/sign-in/policies", area: "signin" }, super_admins: { to: "/roles", area: "roles" }, review: { to: "/reviews", area: "roles" }, records: { to: "/audit", area: "audit" },
};

export default function Security({ loaderData: o }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const can = useCan();
  const met = o.checks.filter((c) => c.met).length, open = o.checks.filter((c) => !c.met);
  const share = o.people ? o.withTwoStep / o.people : 0;
  const about = (id: string) => (id === "super_admins" ? t(o.superAdmins < 2 ? "security.todo.super_admins.few" : "security.todo.super_admins.many", { count: o.superAdmins })
    : id === "records" ? t("security.todo.records.sub", { count: o.keepDays }) : t(`security.todo.${id}.sub`));

  return (
    <>
      <title>{`${t("nav.security")} · Riwaq Admin`}</title>
      <SecurityTop />
      <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1fr)_minmax(0,2.8fr)]">
        <Card dark title={t("security.checks")}>
          <div className="py-12">
            <Donut size={180} label={t("security.met", { met, total: o.checks.length })} slices={[{ label: "met", value: met, tone: "lav" }, { label: "open", value: o.checks.length - met, tone: "dim" }]} />
          </div>
          <p className="text-center text-number-md">{t("security.met", { met, total: o.checks.length })}</p>
          <p className="mt-6 text-center text-small text-on-dark-muted">{t("security.metAbout")}</p>
        </Card>
        <Card title={t("security.recommended")}>
          {open.length === 0 ? <p className="text-small text-muted">{t("security.nothing")}</p> : (
            <ul>{open.map((c) => (
              <li key={c.id} className="flex flex-wrap items-center justify-between gap-12 border-t border-line py-16 first:border-t-0 first:pt-0 last:pb-0">
                <span className="min-w-0"><span className="block font-medium">{t(`security.todo.${c.id}.title`)}</span><span className="block text-small text-muted">{about(c.id)}</span></span>
                {can(WHERE[c.id]?.area ?? "", "view") && <ButtonLink kind="secondary" to={WHERE[c.id]!.to}>{t(`security.todo.${c.id}.go`)}</ButtonLink>}
              </li>
            ))}</ul>
          )}
        </Card>
      </div>
      <div className="mt-16 grid gap-16 md:grid-cols-2 lg:grid-cols-4">
        <StatTile label={t("security.twoStep")} value={format.percent(share)} note={t("security.twoStepNote", { with: o.withTwoStep, count: o.people })}>
          <Progress value={share * 100} label={t("security.twoStep")} />
        </StatTile>
        <StatTile label={t("security.superAdmins")} value={format.number(o.superAdmins)} note={t("security.superAdminsNote")} />
        <StatTile label={t("security.failed")} value={format.number(o.failedSignIns)} note={t("security.last24")} />
        <StatTile label={t("security.refused")} value={format.number(o.refused)} note={t("security.refusedNote")} />
      </div>
      <p className="mt-16 text-small text-muted">{t("security.outside")}</p>
    </>
  );
}
