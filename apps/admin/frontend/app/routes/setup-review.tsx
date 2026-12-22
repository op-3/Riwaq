import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button } from "@riwaq/ui";
import { shortName } from "../components/authority";
import { Panel, StepActions, StepTitle, useSave } from "../components/setup-parts";
import { STEPS, setupApi } from "../lib/setup";
import { useSetupState } from "./setup-shell";

export default function Review() {
  const { t } = useI18n();
  const s = useSetupState();
  const { busy, run, failure } = useSave();
  const a = s.answers;
  const site = a.address ? (a.address.layout === "single-domain" ? a.address.site : `${a.address.portalHost}, ${a.address.adminHost}, ${a.address.ssoHost}`) : null;
  const rows: [string, string | null | undefined, string | null][] = [
    ["organization", a.organization && `${a.organization.nameEn} · ${a.organization.nameAr}`, "organization"],
    ["administrator", a.administrator && s.hasPassword ? a.administrator.email : null, "administrator"],
    ["address", site && `${site}, ${t(a.address!.tls === "auto" ? "setup.review.autoHttps" : "setup.review.ownHttps")}`, "address"],
    ["authorities", s.authorities.length ? s.authorities.map((x) => shortName(x.subject)).join(", ") : t("setup.review.publicOnly"), "address"],
    ["database", t("setup.review.managed"), null],
    ["email", a.email && (a.email.skip ? t("setup.review.noEmail") : a.email.host), "email"],
    ["security", a.security && t(`setup.sec.${a.security.level}`), "security"],
    ["apps", [a.apps?.drive && [t("setup.apps.drive"), a.apps.driveHost], a.apps?.meet && [t("setup.apps.meet"), a.apps.meetHost]].filter(Boolean).flat().filter(Boolean).join(", ") || t("setup.review.noApps"), "apps"],
    ...(a.apps?.meet ? [["meetings", a.meetings && [a.meetings.mediaAddress, t(a.meetings.media ? "center.meet.here" : "center.meet.own"), a.meetings.recording && t("center.meet.recording"), a.meetings.captions && t("setup.meetings.captions")].filter(Boolean).join(", "), "meetings"] as [string, string | undefined, string]] : []),
  ];
  const path = (key: string) => STEPS.find((x) => x.key === key)!.path;
  return (
    <>
      <StepTitle title={t("setup.review.title")} />
      <Panel className="py-8 md:py-12">
        <dl>
          {rows.map(([key, value, edit]) => (
            <div key={key} className="flex items-center gap-16 border-b border-line py-16 last:border-b-0">
              <dt className="w-160 shrink-0 text-small text-muted">{t(`setup.review.${key}`)}</dt>
              <dd className={value ? "min-w-0 flex-1 text-body break-words" : "min-w-0 flex-1 text-body text-bad"}><bdi>{value || t("setup.review.missing")}</bdi></dd>
              {edit && <Link to={path(edit)} className="text-small font-medium text-violet" aria-label={t("setup.review.editOne", { what: t(`setup.review.${key}`) })}>{t("setup.review.edit")}</Link>}
            </div>
          ))}
        </dl>
      </Panel>
      <p className="mt-12 text-caption text-muted">{t("setup.review.later")}</p>
      {s.missing.length > 0 && <div className="mt-16"><Alert tone="warn" title={t("setup.review.incomplete")} /></div>}
      {failure}
      <StepActions back={a.apps?.meet ? "/setup/meetings" : "/setup/apps"}>
        <Button disabled={s.missing.length > 0} loading={busy} onClick={() => run(() => setupApi.post("/install"), "/setup/install")}>{t("setup.review.install")}</Button>
      </StepActions>
    </>
  );
}
