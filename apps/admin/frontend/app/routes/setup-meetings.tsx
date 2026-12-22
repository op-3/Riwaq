import { useState } from "react";
import { Navigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, ChoiceCard, Field, SettingRow, Switch, TextInput } from "@riwaq/ui";
import { Panel, StepActions, StepTitle, submit, useSave } from "../components/setup-parts";
import { setupApi } from "../lib/setup";
import { useSetupState } from "./setup-shell";

/** The wizard is opened at the server's own address, which is usually where meetings reach it too. */
const here = () => (/^(\d{1,3}\.){3}\d{1,3}$/.test(location.hostname) && !location.hostname.startsWith("127.") ? location.hostname : "");

/** Riwaq Meet's own questions: where its sound and picture go, and its optional parts. */
export default function Meetings() {
  const { t } = useI18n();
  const { answers } = useSetupState();
  const drive = Boolean(answers.apps?.drive);
  const [v, setV] = useState({ mediaAddress: answers.meetings?.mediaAddress || here(), media: answers.meetings?.media ?? true, recording: answers.meetings?.recording ?? drive, captions: answers.meetings?.captions ?? false });
  const { busy, run, fieldError, failure, touch } = useSave();
  if (!answers.apps?.meet) return <Navigate to="/setup/apps" replace />;
  const recording = v.recording && v.media && drive;
  return (
    <form onSubmit={submit(() => run(() => setupApi.put("/answers/meetings", { ...v, recording }), "/setup/review"))}>
      <StepTitle title={t("setup.meetings.title")} sub={t("setup.meetings.sub")} />
      <Panel>
        <fieldset>
          <legend className="text-small font-medium">{t("center.meet.media")}</legend>
          <p className="mb-12 text-small text-muted">{t("center.meet.mediaHint")}</p>
          <div className="grid gap-12 md:grid-cols-2">
            <ChoiceCard name="media" checked={v.media} onChange={() => setV({ ...v, media: true })} title={t("center.meet.here")} hint={t("setup.meetings.hereHint")} />
            <ChoiceCard name="media" checked={!v.media} onChange={() => setV({ ...v, media: false })} title={t("center.meet.own")} hint={t("center.meet.ownHint")} />
          </div>
        </fieldset>
        <Field label={t("center.meet.publicAddress")} hint={t("center.meet.publicHint")} error={fieldError("mediaAddress")} className="mt-24">
          <TextInput ltr required value={v.mediaAddress} onChange={(e) => { setV({ ...v, mediaAddress: e.target.value }); touch("mediaAddress"); }} placeholder="203.0.113.24" autoComplete="off" spellCheck={false} />
        </Field>
        <div className="mt-24 border-t border-line pt-16">
          <SettingRow title={t("center.meet.recording")} hint={t(!drive ? "center.meet.recordingNeedsDrive" : !v.media ? "center.meet.recordingNeedsMedia" : "setup.meetings.recordingHint")}>
            <Switch label={t("center.meet.recording")} checked={recording} disabled={!drive || !v.media} onChange={(on) => setV({ ...v, recording: on })} />
          </SettingRow>
          <SettingRow title={t("setup.meetings.captions")} hint={t("setup.meetings.captionsHint")}>
            <Switch label={t("setup.meetings.captions")} checked={v.captions} onChange={(on) => setV({ ...v, captions: on })} />
          </SettingRow>
        </div>
      </Panel>
      <div className="mt-16"><Alert tone="info" title={t("center.meet.portsTitle")}>{t("center.meet.ports")} {t("setup.meetings.notTested")}</Alert></div>
      {failure}
      <StepActions back="/setup/apps"><Button type="submit" loading={busy}>{t("setup.continue")}</Button></StepActions>
    </form>
  );
}
