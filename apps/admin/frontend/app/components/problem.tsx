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
  if (api?.code === "not_admin")
    return <StateMessage page art={denied} title={t("state.notAdmin")} actions={<Button onClick={signOut}>{t("shell.signOut")}</Button>}>{t("state.notAdminHint")}</StateMessage>;
  if (api?.status === 403)
    return <StateMessage page art={denied} title={t("state.denied")}>{t(api.code === "network_not_allowed" ? "error.network_not_allowed" : "state.deniedHint")}</StateMessage>;
  if (error instanceof TypeError) return <StateMessage page art={offline} title={t("state.offline")} actions={retry}>{t("state.offlineHint")}</StateMessage>;
  return (
    <StateMessage page art={alert} title={t("state.error")} actions={retry}>
      {t("state.errorHint")}{api?.problem.requestId && <span className="mt-8 block text-caption" dir="ltr">{api.problem.requestId}</span>}
    </StateMessage>
  );
}
