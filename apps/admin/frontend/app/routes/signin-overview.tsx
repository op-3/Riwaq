import { useI18n } from "@riwaq/i18n";
import { Alert, Bars, ButtonLink, Card, PageTitle, Progress, StatTile } from "@riwaq/ui";
import { Header } from "../components/header";
import { SignInTabs } from "../components/signin-parts";
import { ReconciliationCard } from "../components/reconciliation";
import { api, type Reconciliation, type SignInOverview } from "../lib/api";
import { fullName } from "../lib/full-name";
import type { Route } from "./+types/signin-overview";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const [overview, match] = await Promise.all([
    api.get<SignInOverview>("/sign-in/overview", undefined, request.signal),
    api.get<{ last: Reconciliation | null }>("/sign-in/reconciliation", undefined, request.signal),
  ]);
  return { ...overview, match: match.last };
}

export default function Overview({ loaderData: { signIns, people, failed, hours, coverage, locked, match } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const share = (n: number, of: number) => (of ? Math.round((n / of) * 100) : 0);
  // Every hour up to the last one, at least eight, so that a quiet hour shows as a gap.
  const to = Math.max(7, hours.at(-1)?.hour ?? 0), from = Math.min(hours[0]?.hour ?? 0, to - 7);
  const bars = hours.length === 0 ? [] : Array.from({ length: to - from + 1 }, (_, i) => ({ label: String(from + i), value: hours.find((h) => h.hour === from + i)?.signIns ?? 0 }));
  const busiest = bars.reduce((best, b, i) => (b.value > bars[best]!.value ? i : best), 0);
  return (
    <>
      <title>{`${t("signIn.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("signIn.title")} /></Header>
      <SignInTabs />
      <div className="grid gap-16 lg:grid-cols-[1fr_360px]">
        <Card dark title={t("signIn.today")} action={<span className="text-small text-on-dark-muted">{t("groups.people", { count: people })}</span>}>
          {bars.length > 0 ? <Bars dark bars={bars} highlight={busiest} height={160} label={t("signIn.today")} /> : <p className="py-64 text-center text-small text-on-dark-muted">{t("signIn.noneToday")}</p>}
        </Card>
        <div className="grid gap-16 max-lg:md:grid-cols-2">
          <StatTile label={t("signIn.successRate")} value={signIns + failed ? format.percent(signIns / (signIns + failed)) : "–"} note={t("signIn.failedTries", { count: failed })} />
          <StatTile label={t("signIn.coverage")} value={coverage.people ? format.percent(coverage.twoStep / coverage.people) : "–"} note={t("signIn.ofPeople", { count: coverage.twoStep, total: coverage.people })}>
            <Progress tone="lav" label={t("signIn.coverage")} value={share(coverage.twoStep, coverage.people)} />
          </StatTile>
        </div>
      </div>
      <div className="mt-16 grid items-start gap-16 lg:grid-cols-[1fr_360px]">
        <Card title={t("signIn.setUp")}>
          <ul className="flex flex-col gap-14">
            {([["otp", coverage.otp], ["webauthn", coverage.securityKey], ["webauthn-passwordless", coverage.passkey], ["recovery-authn-codes", coverage.recoveryCodes], ["none", coverage.people - coverage.twoStep]] as const).map(([key, n]) => (
              <li key={key} className="grid grid-cols-[minmax(0,180px)_1fr_48px] items-center gap-12 text-small">
                <span>{t(`signIn.method.${key}`)}</span><Progress tone="lav" label={t(`signIn.method.${key}`)} value={share(n, coverage.people)} /><span className="text-end font-medium">{format.percent(coverage.people ? n / coverage.people : 0)}</span>
              </li>
            ))}
          </ul>
        </Card>
        <Card title={t("signIn.attention")}>
          {locked.length === 0 ? <p className="text-small text-muted">{t("signIn.nothing")}</p> : (
            <ul className="flex flex-col gap-12">{locked.map((p) => (
              <li key={p.id}><Alert tone="bad" title={t("signIn.isLocked", { name: fullName(p) })} action={<ButtonLink kind="secondary" to={`/people/${p.id}`}>{t("signIn.open")}</ButtonLink>}>{t("signIn.triesFrom", { count: p.failures, ip: p.ip })}</Alert></li>
            ))}</ul>
          )}
        </Card>
      </div>
      <div className="mt-16"><ReconciliationCard last={match} /></div>
    </>
  );
}
