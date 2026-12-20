import { useI18n } from "@riwaq/i18n";
import { Badge } from "@riwaq/ui";

/** A certificate authority as Riwaq reads it from its certificate. */
export type Authority = { fingerprint: string; subject: string; issuer: string; notBefore: string; notAfter: string; selfSigned: boolean };

const DAY = 24 * 60 * 60 * 1000;

/** Whole days left, and whether it is close enough to warn about (30 days, as for SAML certificates). */
export function daysLeft(a: Pick<Authority, "notAfter">, now = Date.now()) {
  const days = Math.floor((new Date(a.notAfter).getTime() - now) / DAY);
  return { days, expired: new Date(a.notAfter).getTime() <= now, soon: days < 30 };
}

/** The common name, for a sentence; the whole subject is shown next to it. */
export function shortName(subject: string) {
  const cn = /(?:^|,)CN=((?:\\,|[^,])+)/.exec(subject)?.[1];
  return (cn ?? subject).replaceAll("\\,", ",");
}

export function ExpiryBadge({ authority }: { authority: Pick<Authority, "notAfter"> }) {
  const { t } = useI18n();
  const left = daysLeft(authority);
  if (left.expired) return <Badge tone="bad">{t("ca.expired")}</Badge>;
  if (left.soon) return <Badge tone="warn">{t("ca.expiresIn", { count: Math.max(left.days, 0) })}</Badge>;
  return <Badge tone="ok">{t("ca.valid")}</Badge>;
}

/** Subject, issuer, validity and fingerprint: what an administrator checks before an authority is trusted. */
export function AuthorityDetails({ authority: a }: { authority: Authority }) {
  const { t, format } = useI18n();
  const row = "grid gap-2 md:grid-cols-[160px_1fr] md:gap-12";
  return (
    <dl className="flex flex-col gap-8 text-small">
      <div className={row}><dt className="text-muted">{t("ca.subject")}</dt><dd dir="ltr" className="break-all [html[dir=rtl]_&]:text-right">{a.subject}</dd></div>
      <div className={row}><dt className="text-muted">{t("ca.issuer")}</dt><dd dir="ltr" className="break-all [html[dir=rtl]_&]:text-right">{a.selfSigned ? t("ca.selfSigned") : a.issuer}</dd></div>
      <div className={row}><dt className="text-muted">{t("ca.validity")}</dt>
        <dd className="flex flex-wrap items-center gap-8">{t("ca.period", { from: format.date(a.notBefore), until: format.date(a.notAfter) })} <ExpiryBadge authority={a} /></dd></div>
      <div className={row}><dt className="text-muted">{t("ca.fingerprint")}</dt>
        <dd dir="ltr" className="break-all font-mono text-caption [html[dir=rtl]_&]:text-right">{a.fingerprint.match(/.{2}/g)?.join(":").toUpperCase()}</dd></div>
    </dl>
  );
}
