import { useEffect } from "react";
import { Navigate, useRevalidator } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, ButtonLink, Icon, Progress, Spinner } from "@riwaq/ui";
import { Panel, StepTitle, useSave } from "../components/setup-parts";
import { DownloadLog, LogLines } from "../components/setup-log";
import { setupApi } from "../lib/setup";
import { useSetupState } from "./setup-shell";

/** Where a failure is fixed, when it is an answer that has to change. */
const FIX: Record<string, string> = { password_refused: "/setup/administrator", agent_bad_certificate: "/setup/address", agent_no_certificate: "/setup/address", has_owner: "" };

export default function Install() {
  const { t, format } = useI18n();
  const s = useSetupState();
  const { revalidate } = useRevalidator();
  const retry = useSave();
  const running = s.phase === "installing";
  useEffect(() => {
    if (!running) return;
    const id = setInterval(() => { if (!document.hidden) revalidate(); }, 1500);
    return () => clearInterval(id);
  }, [running, revalidate]);
  if (s.phase === "collecting" && !s.progress.failure) return <Navigate to="/setup/review" replace />;

  const steps = s.progress.steps;
  const done = steps.filter((x) => x.state === "done").length;
  const f = s.progress.failure;
  const took = (a?: string, b?: string) => (a && b ? Math.max(1, Math.round((Date.parse(b) - Date.parse(a)) / 1000)) : null);
  if (f && !running) {
    const fix = FIX[f.code];
    return (
      <>
        <StepTitle title={t("setup.install.stopped")} sub={t(`setup.error.${f.code}`) === `setup.error.${f.code}` ? f.detail : t(`setup.error.${f.code}`)} />
        <Alert tone="info" title={t("setup.install.nothingLost")}>{t("setup.install.nothingLostHint")}</Alert>
        <div className="mt-16"><LogLines label={t("setup.log.title")} lines={s.progress.log.slice(-6)} /></div>
        {retry.failure}
        <div className="mt-24 flex flex-wrap items-center justify-between gap-12">
          <div className="flex gap-8"><DownloadLog lines={s.progress.log} /><ButtonLink kind="ghost" icon="scroll-text" to="/setup/log">{t("setup.log.show")}</ButtonLink></div>
          <div className="flex gap-12">
            {fix && <ButtonLink kind="secondary" to={fix}>{t("setup.install.change")}</ButtonLink>}
            <Button icon="rotate-ccw" loading={retry.busy} onClick={() => retry.run(() => setupApi.post("/install"))}>{t("setup.install.retry")}</Button>
          </div>
        </div>
      </>
    );
  }
  return (
    <>
      <StepTitle title={t("setup.install.title")} sub={t("setup.install.sub")} />
      <div className="mb-20 flex items-center gap-16">
        <Progress className="flex-1" tone="lav" value={steps.length ? done / steps.length : 0} label={t("setup.install.title")} />
        <span className="text-section tabular-nums">{format.percent(steps.length ? done / steps.length : 0)}</span>
      </div>
      <Panel className="py-8 md:py-12">
        <ol>
          {steps.map((x) => (
            <li key={x.name} className="flex items-center gap-12 border-b border-line py-16 last:border-b-0">
              {x.state === "done" ? <Icon name="circle-check" size={20} className="text-ok" /> : x.state === "running" ? <span className="text-violet"><Spinner size={20} /></span> : x.state === "failed" ? <Icon name="circle-x" size={20} className="text-bad" /> : <span aria-hidden className="size-20 rounded-pill bg-line" />}
              <span className={x.state === "waiting" ? "flex-1 text-body text-muted" : "flex-1 text-body font-medium"}>{t(`setup.install.step.${x.name}`)}</span>
              {x.state === "done" && took(x.startedAt, x.endedAt) !== null && <span className="text-small text-muted">{t("setup.install.seconds", { n: format.number(took(x.startedAt, x.endedAt)!) })}</span>}
            </li>
          ))}
        </ol>
      </Panel>
      <div className="mt-24"><ButtonLink kind="secondary" icon="scroll-text" to="/setup/log">{t("setup.log.show")}</ButtonLink></div>
    </>
  );
}
