import arcade from "@riwaq/assets/brand/artwork/arcade-wide.svg";
import mark from "@riwaq/assets/brand/logo/riwaq-mark-dark.svg";
import { useEffect, useState } from "react";
import { redirect } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { ButtonLink } from "@riwaq/ui";
import { setupApi, setupGone, throughRestarts, type SetupState } from "../lib/setup";
import type { Route } from "./+types/setup-done";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  try {
    const s = await throughRestarts(() => setupApi.get<SetupState>("/state", undefined, request.signal), request.signal);
    if (s.phase !== "done") throw redirect("/setup/install");
    return s;
  } catch (e) {
    if (e instanceof ApiError) throw redirect("/setup");
    throw e;
  }
}

export default function Done({ loaderData: s }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const [closed, setClosed] = useState<"closing" | "closed" | "failed">("closing");
  // Setup closes itself now: the setup code, its address and the wizard go. "Closed" is said only once this page
  // sees that the wizard is gone; the page itself stays as it is.
  useEffect(() => {
    const stop = new AbortController();
    setupApi.post("/cleanup")
      .then(() => setupGone(stop.signal))
      .then((gone) => { if (!stop.signal.aborted) setClosed(gone ? "closed" : "failed"); }, () => { if (!stop.signal.aborted) setClosed("failed"); });
    return () => stop.abort();
  }, []);
  const { startedAt, endedAt } = s.progress;
  const minutes = startedAt && endedAt ? Math.max(1, Math.round((Date.parse(endedAt) - Date.parse(startedAt)) / 60_000)) : null;
  return (
    <div className="min-h-dvh bg-ink md:p-12">
      <main id="main" className="relative flex min-h-dvh flex-col items-center overflow-hidden bg-lav px-24 text-center md:min-h-[calc(100dvh-24px)] md:rounded-shell">
        <div className="relative z-10 mt-[18dvh] flex flex-col items-center">
          <img src={mark} alt="" width={64} height={64} />
          <h1 className="mt-24 text-display">{t("setup.done.title")}</h1>
          <p className="mt-12 max-w-560 text-body">
            {minutes !== null && `${t("setup.done.took", { count: minutes })} `}
            {t("setup.done.signIn", { email: s.answers.administrator?.email ?? "" })}
          </p>
          {s.adminUrl && <div className="mt-24"><ButtonLink to={`${s.adminUrl}/`} external>{t("setup.done.open")}</ButtonLink></div>}
          {s.adminUrl && <p className="mt-12 text-small"><bdi dir="ltr">{s.adminUrl}/</bdi></p>}
          <p className="mt-16 max-w-460 text-caption text-muted">{t(`setup.done.${closed}`)}</p>
        </div>
        <img src={arcade} alt="" className="pointer-events-none absolute inset-x-0 bottom-0 w-full" />
      </main>
    </div>
  );
}
