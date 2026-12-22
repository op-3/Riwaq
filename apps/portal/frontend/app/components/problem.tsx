import denied from "@riwaq/assets/illustrations/access-denied.svg";
import offline from "@riwaq/assets/illustrations/no-connection.svg";
import expired from "@riwaq/assets/illustrations/session-expired.svg";
import alert from "@riwaq/assets/illustrations/service-alert.svg";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Button, StateMessage } from "@riwaq/ui";
import { signOut } from "../lib/api";

/** Whole-page state for a page that could not load. */
export function Problem({ error }: { error: unknown }) {
  const { t } = useI18n();
  const api = error instanceof ApiError ? error : null;
  const retry = <Button icon="rotate-ccw" onClick={() => location.reload()}>{t("state.retry")}</Button>;
  // The browser is already on its way to the sign-in page. The button is for when that was interrupted.
  if (api?.status === 401)
    return <StateMessage page art={expired} title={t("state.signedOut")} actions={<Button onClick={() => location.reload()}>{t("state.signIn")}</Button>}>{t("state.signedOutHint")}</StateMessage>;
  // Refused for who the person is: the reason the directory gives, in the words of each.
  if (api?.status === 403) {
    const which = api.code === "unknown_person" ? "unknown" : api.code === "deleted" ? "removed" : "suspended";
    const out = <Button kind="secondary" onClick={signOut}>{t("menu.signOut")}</Button>;
    return <StateMessage page art={denied} title={t(`state.${which}`)} actions={which === "unknown" ? <>{retry}{out}</> : out}>{t(`state.${which}Hint`)}</StateMessage>;
  }
  if (api?.code === "directory_unavailable") return <StateMessage page art={alert} title={t("state.notReady")} actions={retry}>{t("state.notReadyHint")}</StateMessage>;
  if (error instanceof TypeError) return <StateMessage page art={offline} title={t("state.offline")} actions={retry}>{t("state.offlineHint")}</StateMessage>;
  return (
    <StateMessage page art={alert} title={t("state.error")} actions={retry}>
      {t("state.errorHint")}{api?.problem.requestId && <span className="mt-8 block text-caption" dir="ltr">{api.problem.requestId}</span>}
    </StateMessage>
  );
}
