import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, ChoiceCard } from "@riwaq/ui";
import { StepActions, StepTitle, submit, useSave } from "../components/setup-parts";
import { next, previous, setupApi } from "../lib/setup";
import { useSetupState } from "./setup-shell";

export default function Security() {
  const { t } = useI18n();
  const { answers } = useSetupState();
  const [level, setLevel] = useState(answers.security?.level ?? "standard");
  const { busy, run, failure } = useSave();
  return (
    <form onSubmit={submit(() => run(() => setupApi.put("/answers/security", { level }), next("security")))}>
      <StepTitle title={t("setup.sec.title")} sub={t("setup.sec.sub")} />
      <div className="flex flex-col gap-12">
        <ChoiceCard name="level" checked={level === "standard"} onChange={() => setLevel("standard")} icon="shield" title={t("setup.sec.standard")} hint={t("setup.sec.standardHint")} />
        <ChoiceCard name="level" checked={level === "government"} onChange={() => setLevel("government")} icon="shield-check" title={t("setup.sec.government")} hint={t("setup.sec.governmentHint")} />
      </div>
      {answers.administrator && level === "government" && <p className="mt-12 text-small text-muted">{t("setup.sec.again")}</p>}
      {failure}
      <StepActions back={previous("security")}><Button type="submit" loading={busy}>{t("setup.continue")}</Button></StepActions>
    </form>
  );
}
