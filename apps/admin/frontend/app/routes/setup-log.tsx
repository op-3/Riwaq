import { useEffect } from "react";
import { useRevalidator } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { ButtonLink } from "@riwaq/ui";
import { StepTitle } from "../components/setup-parts";
import { DownloadLog, LogLines } from "../components/setup-log";
import { useSetupState } from "./setup-shell";

export default function Log() {
  const { t } = useI18n();
  const s = useSetupState();
  const { revalidate } = useRevalidator();
  useEffect(() => {
    if (s.phase !== "installing") return;
    const id = setInterval(() => { if (!document.hidden) revalidate(); }, 1500);
    return () => clearInterval(id);
  }, [s.phase, revalidate]);
  return (
    <>
      <StepTitle title={t("setup.log.title")} />
      {s.progress.log.length ? <LogLines label={t("setup.log.title")} lines={s.progress.log} /> : <p className="text-body text-muted">{t("setup.log.empty")}</p>}
      <div className="mt-24 flex flex-wrap items-center justify-between gap-12">
        <DownloadLog lines={s.progress.log} />
        <ButtonLink to="/setup/install">{t("setup.log.back")}</ButtonLink>
      </div>
    </>
  );
}
