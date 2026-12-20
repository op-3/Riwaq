import admin from "@riwaq/assets/brand/app-icons/admin.svg";
import drive from "@riwaq/assets/brand/app-icons/drive.svg";
import portal from "@riwaq/assets/brand/app-icons/portal.svg";
import sso from "@riwaq/assets/brand/app-icons/sso.svg";
import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Checkbox, Field, TextInput } from "@riwaq/ui";
import { Panel, StepActions, StepTitle, submit, useSave } from "../components/setup-parts";
import { next, previous, setupApi } from "../lib/setup";
import { useSetupState } from "./setup-shell";

/** Riwaq Drive is installed with Riwaq unless it is left out here; it can be installed later from the Application Center. */
export default function Apps() {
  const { t } = useI18n();
  const { answers } = useSetupState();
  const own = answers.address?.layout === "subdomains";
  const domain = answers.address?.portalHost?.split(".").slice(1).join(".");
  const [chosen, setChosen] = useState(answers.apps?.drive ?? true);
  const [host, setHost] = useState(answers.apps?.driveHost || (domain ? `drive.${domain}` : ""));
  const { busy, run, fieldError, failure } = useSave();
  return (
    <form onSubmit={submit(() => run(() => setupApi.put("/answers/apps", { drive: chosen, driveHost: own && chosen ? host : "" }), next("apps")))}>
      <StepTitle title={t("setup.apps.title")} sub={t("setup.apps.sub")} />
      <Panel className={chosen ? "ring-2 ring-lav-deep" : undefined}>
        <div className="flex items-center gap-20">
          <img src={drive} alt="" width={80} height={80} className="shrink-0" />
          <div className="min-w-0 flex-1">
            <p className="text-section">{t("setup.apps.drive")}</p>
            <p className="mt-4 text-body text-muted">{t("setup.apps.driveHint")}</p>
          </div>
          <Checkbox checked={chosen} onChange={setChosen} label={t("setup.apps.install", { name: t("setup.apps.drive") })} hideLabel />
        </div>
        {own && chosen && (
          <Field label={t("setup.apps.host")} hint={t(answers.address?.tls === "own" ? "setup.apps.hostOwnHint" : "setup.apps.hostHint")} error={fieldError("driveHost")} className="mt-20">
            <TextInput ltr required value={host} onChange={(e) => setHost(e.target.value)} autoComplete="off" spellCheck={false} />
          </Field>
        )}
      </Panel>
      <p className="mb-12 mt-28 text-small text-muted">{t("setup.apps.always")}</p>
      <ul className="grid gap-12 md:grid-cols-3">
        {[[admin, "admin"], [sso, "sso"], [portal, "portal"]].map(([icon, key]) => (
          <li key={key} className="flex items-center gap-14 rounded-lg bg-surface p-16">
            <img src={icon} alt="" width={40} height={40} />
            <span className="text-body font-medium">{t(`setup.apps.${key}`)}</span>
          </li>
        ))}
      </ul>
      {failure}
      <StepActions back={previous("apps")}><Button type="submit" loading={busy}>{t("setup.continue")}</Button></StepActions>
    </form>
  );
}
