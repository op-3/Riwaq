import arcade from "@riwaq/assets/brand/artwork/arcade-tall.svg";
import mark from "@riwaq/assets/brand/logo/riwaq-mark-dark.svg";
import { useState } from "react";
import { useNavigate } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n, type Lang } from "@riwaq/i18n";
import { Alert, Button, Field, Select, TextInput } from "@riwaq/ui";
import { submit } from "../components/setup-parts";
import { setupApi, type SetupState } from "../lib/setup";
import type { Route } from "./+types/setup";

type Door = { kind: "open"; state: SetupState } | { kind: "code" } | { kind: "closed" };

export async function clientLoader({ request }: Route.ClientLoaderArgs): Promise<Door> {
  try {
    return { kind: "open", state: await setupApi.get<SetupState>("/state", undefined, request.signal) };
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) return { kind: "code" };
    // Admin's own server has no setup: this page then belongs to an installation that is set up.
    if (e instanceof ApiError && (e.status === 410 || e.status === 404)) return { kind: "closed" };
    throw e;
  }
}

const where = (s: SetupState) => (s.phase === "done" ? "/setup/done" : s.phase !== "collecting" ? "/setup/install" : "/setup/requirements");

export default function Welcome({ loaderData: door }: Route.ComponentProps) {
  const { t, lang, setLang } = useI18n();
  const navigate = useNavigate();
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);

  const start = async () => {
    if (door.kind === "open") return navigate(where(door.state));
    setBusy(true);
    setProblem(null);
    try {
      const state = await setupApi.post<SetupState>("/session", { code: code.trim() });
      navigate(where(state));
    } catch (e) {
      const known = e instanceof ApiError && ["setup_code", "setup_locked", "setup_done"].includes(e.code);
      setProblem(known ? t(`setup.error.${(e as ApiError).code}`) : t("state.offlineHint"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="min-h-dvh bg-ink p-0 md:p-12">
      <main id="main" className="relative flex min-h-dvh overflow-hidden bg-lav md:min-h-[calc(100dvh-24px)] md:rounded-shell">
        <div className="relative z-10 flex flex-1 flex-col px-24 py-32 md:px-64 md:py-56 lg:max-w-[46%]">
          <img src={mark} alt={t("setup.brand")} width={44} height={44} />
          <div className="my-auto py-40">
            {door.kind === "closed" ? (
              <>
                <h1 className="text-display leading-tight">{t("setup.closed")}</h1>
                <p className="mt-12 max-w-460 text-body">{t("setup.closedHint")}</p>
              </>
            ) : (
              <form onSubmit={submit(start)} className="flex flex-col">
                <h1 className="text-display leading-tight">{t("setup.welcome")}</h1>
                <p className="mt-12 max-w-460 text-body">{t("setup.welcomeHint")}</p>
                <div className="mt-28 flex max-w-300 flex-col gap-16">
                  <Field label={t("setup.language")}>
                    <Select value={lang} onChange={(e) => setLang(e.target.value as Lang)} options={[{ value: "en", label: "English" }, { value: "ar", label: "العربية" }]} />
                  </Field>
                  {door.kind === "code" && (
                    <Field label={t("setup.code")} hint={t("setup.codeHint")}>
                      <TextInput ltr required autoComplete="off" spellCheck={false} value={code} onChange={(e) => setCode(e.target.value)} />
                    </Field>
                  )}
                </div>
                {problem && <div className="mt-16 max-w-460"><Alert tone="bad" title={problem} /></div>}
                <div className="mt-20"><Button type="submit" loading={busy}>{door.kind === "open" && door.state.missing.length < 5 ? t("setup.continueSetup") : t("setup.start")}</Button></div>
              </form>
            )}
          </div>
          <p className="text-small">{t("setup.byline")}</p>
        </div>
        <img src={arcade} alt="" className="pointer-events-none absolute inset-y-0 end-0 hidden h-full w-[54%] object-cover object-left lg:block rtl:-scale-x-100" />
      </main>
    </div>
  );
}
