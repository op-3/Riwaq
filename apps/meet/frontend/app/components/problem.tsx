import denied from "@riwaq/assets/illustrations/access-denied.svg";
import offline from "@riwaq/assets/illustrations/no-connection.svg";
import noResults from "@riwaq/assets/illustrations/no-results.svg";
import expired from "@riwaq/assets/illustrations/session-expired.svg";
import alert from "@riwaq/assets/illustrations/service-alert.svg";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Button, ButtonLink, StateMessage } from "@riwaq/ui";
import { signOut } from "../lib/api";

// Why the directory refuses Meet to the person, and the state each reason shows.
const PERSON: Record<string, string> = { unknown_person: "unknown", deleted: "removed", suspended: "suspended", no_access: "noAccess", app_off: "off", maintenance: "maintenance" };

/** Whole-page state for a page that could not load. */
export function Problem({ error }: { error: unknown }) {
  const { t } = useI18n();
  const api = error instanceof ApiError ? error : null;
  const retry = <Button icon="rotate-ccw" onClick={() => location.reload()}>{t("state.retry")}</Button>;
  const home = <ButtonLink kind="secondary" to="/">{t("state.toHome")}</ButtonLink>;
  // The browser is already on its way to the sign-in page. The button is for when that was interrupted.
  if (api?.status === 401)
    return <StateMessage page art={expired} title={t("state.signedOut")} actions={<Button onClick={() => location.reload()}>{t("state.signIn")}</Button>}>{t("state.signedOutHint")}</StateMessage>;
  const which = api && (api.status === 403 || api.status === 503) ? PERSON[api.code] : undefined;
  if (which) {
    const out = <Button kind="secondary" onClick={signOut}>{t("menu.signOut")}</Button>;
    return <StateMessage page art={denied} title={t(`state.${which}`)} actions={which === "unknown" || which === "maintenance" || which === "off" ? <>{retry}{out}</> : out}>{t(`state.${which}Hint`)}</StateMessage>;
  }
  if (api?.status === 404) return <StateMessage page art={noResults} title={t("state.notFound")} actions={home}>{t("state.notFoundHint")}</StateMessage>;
  if (api?.status === 403) return <StateMessage page art={denied} title={t("state.forbidden")} actions={home}>{t("state.forbiddenHint")}</StateMessage>;
  if (api?.code === "directory_unavailable") return <StateMessage page art={alert} title={t("state.notReady")} actions={retry}>{t("state.notReadyHint")}</StateMessage>;
  // Browsers say a request failed with a TypeError of their own wording; any other TypeError is a fault of the page.
  if (error instanceof TypeError && /fetch|network|load failed/i.test(error.message)) return <StateMessage page art={offline} title={t("state.offline")} actions={retry}>{t("state.offlineHint")}</StateMessage>;
  return (
    <StateMessage page art={alert} title={t("state.error")} actions={retry}>
      {t("state.errorHint")}{api?.problem.requestId && <span className="mt-8 block text-caption" dir="ltr">{api.problem.requestId}</span>}
    </StateMessage>
  );
}

/** A short message for a failed action, from the server's answer. */
export function failure(t: (k: string) => string, err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 429) return t("errors.rate");
    if (err.status === 403) return t("errors.forbidden");
    if (err.status === 409) return t("errors.conflict");
    return t("errors.other");
  }
  return t("errors.network");
}
