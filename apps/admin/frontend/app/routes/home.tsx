import { useEffect } from "react";
import { Link, useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import denied from "@riwaq/assets/illustrations/access-denied.svg";
import { Badge, Bars, Card, Icon, IconTile, MoreLink, PageTitle, StateMessage, TwoLine, type IconName } from "@riwaq/ui";
import { APP_ICON, StateBadge, useAppNames } from "../components/apps-parts";
import { Header } from "../components/header";
import { LastBackup, ServerUse, UpdateReady } from "../components/home-server";
import { useActionName } from "../lib/action-name";
import { api, type Overview } from "../lib/api";
import { useCan, useMe } from "../lib/me";
import type { Route } from "./+types/home";

const SERVICE_ICON: Record<string, IconName> = { database: "database", sessions: "layers", sso: "key-round" };

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return api.get<Overview>("/overview", undefined, request.signal);
}

/** The first page: what Riwaq knows right now. Someone who may see none of it is sent to their first section. */
export default function Home({ loaderData: o }: Route.ComponentProps) {
  const { t, format, lang } = useI18n();
  const can = useCan(), me = useMe();
  const navigate = useNavigate();
  const action = useActionName();
  const appNames = useAppNames();
  const empty = !o.health && !o.people && !o.signedIn && !o.failed && !o.apps && !o.activity;
  const first = ["people", "organization", "groups", "roles", "signin", "audit", "settings"].find((a) => can(a, "view"));
  useEffect(() => { if (empty && first) void navigate(first === "settings" ? "/settings/email" : first === "signin" ? "/sign-in" : `/${first}`, { replace: true }); }, [empty, first, navigate]);
  if (empty) return first ? null : <StateMessage art={denied} title={t("state.nothing")}>{t("state.nothingHint")}</StateMessage>;

  const hour = new Date().getHours();
  const greeting = t(hour < 12 ? "home.morning" : hour < 18 ? "home.afternoon" : "home.evening", { name: me.name.split(" ")[0] ?? "" });
  const weekday = new Intl.DateTimeFormat(lang === "ar" ? "ar" : "en", { weekday: "narrow", timeZone: "UTC" });
  const healthy = o.health?.every((h) => h.ok);
  const today = o.signedIn?.at(-1)?.people ?? 0;

  return (
    <>
      <title>{`${t("nav.overview")} · Riwaq Admin`}</title>
      <Header><PageTitle title={greeting} /></Header>
      <UpdateReady />
      <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <div className="grid min-w-0 items-start gap-16 md:grid-cols-2">
          {o.health && (
            <Card title={t("home.health")} action={<Badge tone={healthy ? "ok" : "bad"}>{t(healthy ? "home.operational" : "home.problem")}</Badge>}>
              <ul className="flex flex-col gap-14">
                {o.health.map((h) => (
                  <li key={h.id} className="flex items-center justify-between gap-12">
                    <span className="flex min-w-0 items-center gap-10"><Icon name={SERVICE_ICON[h.id] ?? "server"} size={18} className="shrink-0 text-muted" /><span className="truncate">{t(`home.service.${h.id}`)}</span></span>
                    <span className={`shrink-0 text-small ${h.ok ? "text-muted" : "font-medium text-bad"}`}>{h.ok ? t("home.answers", { ms: format.number(h.ms) }) : t("home.silent")}</span>
                  </li>
                ))}
              </ul>
              <p className="mt-16 text-caption text-muted">{t("home.healthNote")}</p>
            </Card>
          )}
          {o.signedIn && (
            <Card title={t("home.signedIn")} action={<MoreLink to="/sign-in/history">{t("home.history")}</MoreLink>}>
              <p className="mb-16 flex items-baseline gap-8"><span className="text-number">{format.number(today)}</span>{o.people && <span className="text-small text-muted">{t("home.ofActive", { count: o.people.active })}</span>}</p>
              <Bars label={t("home.signedInWeek")} highlight={o.signedIn.length - 1} bars={o.signedIn.map((d) => ({ label: weekday.format(new Date(`${d.day}T12:00:00Z`)), value: d.people }))} />
            </Card>
          )}
          {o.apps && (
            <Card title={t("iapp.title")} action={<MoreLink to="/apps">{t("home.allApps")}</MoreLink>}>
              <ul className="flex flex-col gap-12">
                {o.apps.map((a) => (
                  <li key={a.id} className="flex items-center justify-between gap-12">
                    <TwoLine lead={<IconTile icon={APP_ICON[a.id] ?? "app-window"} size={34} />} title={<Link to={`/apps/${a.id}`} className="hover:underline"><bdi>{appNames.app(a.id)}</bdi></Link>} sub={a.version ? <bdi>{a.version}</bdi> : t("iapp.notReported")} />
                    <StateBadge state={a.state} />
                  </li>
                ))}
              </ul>
            </Card>
          )}
          {o.people && (
            <Card title={t("people.title")} action={<MoreLink to="/people">{t("home.allPeople")}</MoreLink>}>
              <dl className="grid grid-cols-3 gap-12">
                {(["active", "invited", "suspended"] as const).map((k) => (
                  <div key={k}><dt className="text-caption text-muted">{t(`people.statuses.${k}`)}</dt><dd className="text-number-md">{format.number(o.people![k])}</dd></div>
                ))}
              </dl>
            </Card>
          )}
          <ServerUse />
        </div>
        <div className="grid min-w-0 items-start gap-16">
          {o.failed && (
            <Card dark title={t("home.security")}>
              <div className="flex items-start gap-12 rounded-md bg-ink-2 p-14">
                <Icon name={o.failed.failed > 0 ? "shield-alert" : "shield-check"} size={20} className="mt-2 shrink-0 text-lav" />
                <div className="min-w-0">
                  <p>{o.failed.failed > 0 ? t("home.failed", { count: o.failed.failed }) : t("home.noFailed")}</p>
                  <p className="text-small text-on-dark-muted">{o.failed.failed > 0 ? t("home.failedAccounts", { count: o.failed.accounts }) : t("home.last24")}</p>
                </div>
              </div>
              <Link to="/sign-in/history?result=failed" className="mt-14 flex h-44 items-center justify-center rounded-pill bg-lav text-small font-medium text-text hover:bg-lav-soft">{t("home.reviewSignIns")}</Link>
            </Card>
          )}
          <LastBackup />
          {o.activity && (
            <Card title={t("home.activity")}>
              {o.activity.length === 0 ? <p className="text-small text-muted">{t("person.noActivity")}</p> : (
                <ul className="flex flex-col gap-14">
                  {o.activity.map((e) => (
                    <li key={e.id} className="flex items-center justify-between gap-12">
                      <TwoLine title={action(e.action)} sub={<bdi>{[e.actorName, e.resourceName].filter(Boolean).join(" · ")}</bdi>} lead={<IconTile icon={e.outcome === "ok" ? "activity" : "shield-alert"} tone={e.outcome === "ok" ? "lav" : "bad"} size={34} />} />
                      <time dateTime={e.at} className="shrink-0 text-small text-muted">{format.when(e.at)}</time>
                    </li>
                  ))}
                </ul>
              )}
              <div className="mt-16"><MoreLink to="/audit">{t("audit.title")}</MoreLink></div>
            </Card>
          )}
        </div>
      </div>
    </>
  );
}
