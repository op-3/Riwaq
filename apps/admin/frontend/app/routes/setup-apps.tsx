import admin from "@riwaq/assets/brand/app-icons/admin.svg";
import drive from "@riwaq/assets/brand/app-icons/drive.svg";
import meet from "@riwaq/assets/brand/app-icons/meet.svg";
import portal from "@riwaq/assets/brand/app-icons/portal.svg";
import sso from "@riwaq/assets/brand/app-icons/sso.svg";
import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Checkbox, Field, TextInput } from "@riwaq/ui";
import { Panel, StepActions, StepTitle, submit, useSave } from "../components/setup-parts";
import { previous, setupApi } from "../lib/setup";
import { useSetupState } from "./setup-shell";

/** Riwaq Drive is installed with Riwaq unless it is left out here; Riwaq Meet only when it is chosen. Both can be installed later from the Application Center. */
export default function Apps() {
  const { t } = useI18n();
  const { answers } = useSetupState();
  const own = answers.address?.layout === "subdomains";
  const domain = answers.address?.portalHost?.split(".").slice(1).join(".");
  const [v, setV] = useState({
    drive: answers.apps?.drive ?? true, driveHost: answers.apps?.driveHost || (domain ? `drive.${domain}` : ""),
    meet: answers.apps?.meet ?? false, meetHost: answers.apps?.meetHost || (domain ? `meet.${domain}` : ""),
  });
  const { busy, run, fieldError, failure } = useSave();
  return (
    <form onSubmit={submit(() => run(() => setupApi.put("/answers/apps", { ...v, driveHost: own && v.drive ? v.driveHost : "", meetHost: own && v.meet ? v.meetHost : "" }), v.meet ? "/setup/meetings" : "/setup/review"))}>
      <StepTitle title={t("setup.apps.title")} sub={t("setup.apps.sub")} />
      <div className="flex flex-col gap-16">
        {([["drive", drive, "driveHost"], ["meet", meet, "meetHost"]] as const).map(([id, icon, host]) => (
          <Panel key={id} className={v[id] ? "ring-2 ring-lav-deep" : undefined}>
            <div className="flex items-center gap-20">
              <img src={icon} alt="" width={80} height={80} className="shrink-0" />
              <div className="min-w-0 flex-1">
                <p className="text-section">{t(`setup.apps.${id}`)}</p>
                <p className="mt-4 text-body text-muted">{t(`setup.apps.${id}Hint`)}</p>
              </div>
              <Checkbox checked={v[id]} onChange={(on) => setV({ ...v, [id]: on })} label={t("setup.apps.install", { name: t(`setup.apps.${id}`) })} hideLabel />
            </div>
            {own && v[id] && (
              <Field label={t(`setup.apps.${host}`)} hint={t(answers.address?.tls === "own" ? "setup.apps.hostOwnHint" : "setup.apps.hostHint")} error={fieldError(host)} className="mt-20">
                <TextInput ltr required value={v[host]} onChange={(e) => setV({ ...v, [host]: e.target.value })} autoComplete="off" spellCheck={false} />
              </Field>
            )}
          </Panel>
        ))}
      </div>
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
