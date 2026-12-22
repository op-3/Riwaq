import denied from "@riwaq/assets/illustrations/access-denied.svg";
import offline from "@riwaq/assets/illustrations/no-connection.svg";
import noResults from "@riwaq/assets/illustrations/no-results.svg";
import expired from "@riwaq/assets/illustrations/session-expired.svg";
import alert from "@riwaq/assets/illustrations/service-alert.svg";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import sent from "@riwaq/assets/illustrations/email-sent.svg";
import { useState, type ReactNode } from "react";
import { Button, ButtonLink, Dialog, Field, StateMessage, TextArea } from "@riwaq/ui";
import { api, signOut } from "../lib/api";

// Why the directory refuses Drive to the person, and the state each reason shows.
const PERSON: Record<string, string> = { unknown_person: "unknown", deleted: "removed", suspended: "suspended", no_access: "noAccess", app_off: "off", maintenance: "maintenance" };

/** Whole-page state for a page that could not load. */
export function Problem({ error, requestFor }: { error: unknown; requestFor?: string }) {
  const { t } = useI18n();
  const api = error instanceof ApiError ? error : null;
  const retry = <Button icon="rotate-ccw" onClick={() => location.reload()}>{t("state.retry")}</Button>;
  const home = <ButtonLink kind="secondary" to="/my-drive">{t("state.toMyDrive")}</ButtonLink>;
  // The browser is already on its way to the sign-in page. The button is for when that was interrupted.
  if (api?.status === 401)
    return <StateMessage page art={expired} title={t("state.signedOut")} actions={<Button onClick={() => location.reload()}>{t("state.signIn")}</Button>}>{t("state.signedOutHint")}</StateMessage>;
  const which = api?.status === 403 ? PERSON[api.code] : undefined;
  if (which) {
    const out = <Button kind="secondary" onClick={signOut}>{t("menu.signOut")}</Button>;
    return <StateMessage page art={denied} title={t(`state.${which}`)} actions={which === "unknown" || which === "maintenance" ? <>{retry}{out}</> : out}>{t(`state.${which}Hint`)}</StateMessage>;
  }
  // An item that is not there, or that the person may not see, look the same: nothing tells them it exists.
  if (api?.status === 404 && requestFor) return <RequestAccess id={requestFor} home={home} />;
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

/**
 * An item the person may not open, or that is not there: the two look the same. They may ask for access; the
 * request reaches the people who may share it, if it exists.
 */
function RequestAccess({ id, home }: { id: string; home: ReactNode }) {
  const { t } = useI18n();
  const [asking, setAsking] = useState(false);
  const [message, setMessage] = useState("");
  const [state, setState] = useState<"idle" | "busy" | "sent" | "has" | "failed">("idle");
  const send = async () => {
    setState("busy");
    try {
      await api.post(`/items/${id}/requests`, { message });
      setState("sent");
      setAsking(false);
    } catch (err) {
      setState(err instanceof ApiError && err.code === "has_access" ? "has" : "failed");
    }
  };
  if (state === "sent") return <StateMessage page art={sent} title={t("request.sent")} actions={home}>{t("request.sentHint")}</StateMessage>;
  return (
    <>
      <StateMessage page art={denied} title={t("request.title")} actions={<><Button icon="send" onClick={() => setAsking(true)}>{t("request.ask")}</Button>{home}</>}>{t("request.hint")}</StateMessage>
      {asking && (
        <Dialog width={480} icon="lock" tone="lav" title={t("request.ask")} description={t("request.dialogHint")} onClose={() => setAsking(false)} onSubmit={() => void send()}
          footer={<><Button kind="secondary" onClick={() => setAsking(false)}>{t("dialogs.cancel")}</Button><Button type="submit" icon="send" loading={state === "busy"}>{t("request.send")}</Button></>}>
          <Field label={t("request.message")} error={state === "failed" ? t("errors.other") : state === "has" ? t("request.has") : null}>
            <TextArea autoFocus rows={3} maxLength={500} value={message} onChange={(e) => setMessage(e.target.value)} />
          </Field>
        </Dialog>
      )}
    </>
  );
}
