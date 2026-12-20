import { useCallback, useState, type ReactNode } from "react";
import { useRevalidator } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, useToast } from "@riwaq/ui";
import { signIn } from "./api";

type Failure = { text: string; signIn?: boolean };

/**
 * Runs one change: busy state, errors next to their fields, and a reload of the page data.
 * Dialogs pass "inline" and render `failure`, because a toast would sit behind the open dialog.
 */
export function useAction(place: "toast" | "inline" = "toast") {
  const { t } = useI18n();
  const toast = useToast();
  const { revalidate } = useRevalidator();
  const [busy, setBusy] = useState(false);
  const [fields, setFields] = useState<Record<string, string>>({});

  const [failed, setFailed] = useState<Failure | null>(null);

  const run = useCallback(async <T,>(work: () => Promise<T>, success: string | ((result: T) => string)): Promise<boolean> => {
    setBusy(true);
    setFields({});
    setFailed(null);
    const fail = (failure: Failure) => {
      if (place === "inline") setFailed(failure);
      else toast({ tone: failure.signIn ? "info" : "bad", text: failure.text, action: failure.signIn ? { label: t("shell.signInAgain"), run: () => signIn(true) } : undefined });
    };
    try {
      const result = await work();
      await revalidate(); // The page already shows the change when the message appears.
      const text = typeof success === "string" ? success : success(result);
      if (text) toast({ text }); // an empty message means the page itself shows the outcome
      return true;
    } catch (error) {
      if (!(error instanceof ApiError)) fail({ text: t("state.offlineHint") });
      else if (error.code === "fresh_signin_required") fail({ text: t("error.fresh_signin_required"), signIn: true });
      else if (error.problem.fields) setFields(error.problem.fields);
      else {
        const key = `error.${error.code}`, text = t(key, { detail: error.problem.detail ?? "" });
        fail({ text: text === key ? t("state.errorHint") : text });
        if (error.status === 409) void revalidate();
      }
      return false;
    } finally {
      setBusy(false);
    }
  }, [place, revalidate, t, toast]);

  const fieldError = (name: string) => (fields[name] ? t(`field.${fields[name]}`) : null);
  /** Call when the person edits a field, so an old message does not stay under a corrected value. */
  const touch = (name: string) => { if (fields[name]) setFields(({ [name]: _, ...rest }) => rest); };
  const failure: ReactNode = failed && (
    <Alert tone={failed.signIn ? "info" : "bad"} title={failed.text} action={failed.signIn && <Button kind="secondary" onClick={() => signIn(true)}>{t("shell.signInAgain")}</Button>} />
  );
  return { busy, run, fieldError, touch, failure };
}
