import mark from "@riwaq/assets/brand/logo/riwaq-mark-light.svg";
import denied from "@riwaq/assets/illustrations/access-denied.svg";
import noResults from "@riwaq/assets/illustrations/no-results.svg";
import alert from "@riwaq/assets/illustrations/service-alert.svg";
import { useEffect, useState } from "react";
import { useLoaderData, useParams, useRouteError, type ClientLoaderFunctionArgs } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Button, Field, PasswordInput, StateMessage } from "@riwaq/ui";
import { FileIcon } from "../components/file-icon";
import { api, base } from "../lib/api";

type Linked = { name: string; size: number; mime: string; sharedBy: string; expiresAt: string | null; password: boolean; download: boolean; audience: string };
type Info = { file: Linked; organization: { nameEn: string; nameAr: string } };

export async function clientLoader({ params }: ClientLoaderFunctionArgs) {
  return api.get<Info>(`/links/${params.token}`);
}

const contentOf = (token: string, pass?: string) => `${base}api/v1/links/${token}/content${pass ? `?pass=${encodeURIComponent(pass)}` : ""}`;

function Frame({ org, children }: { org?: Info["organization"]; children: React.ReactNode }) {
  const { t, lang, setLang } = useI18n();
  const other = lang === "ar" ? "en" : "ar";
  const name = org ? (lang === "ar" ? org.nameAr || org.nameEn : org.nameEn || org.nameAr) : "";
  return (
    <div className="min-h-dvh bg-ink p-12">
      <div className="flex min-h-[calc(100dvh-24px)] flex-col rounded-shell bg-canvas px-16 py-20 md:px-40">
        <header className="flex items-center justify-between gap-12">
          <span className="flex items-center gap-12"><img src={mark} alt="" width={40} height={40} />{name ? <bdi className="text-card">{name}</bdi> : <span className="text-card">{t("brand.riwaq")}</span>}</span>
          <button type="button" lang={other} onClick={() => setLang(other)} className="rounded-pill px-12 py-6 text-small hover:bg-surface">{t(`langName.${other}`)}</button>
        </header>
        <main className="flex flex-1 items-center justify-center py-24">{children}</main>
      </div>
    </div>
  );
}

/** The page a file's link opens: its name and who shared it, its password when it has one, and the download. */
export default function LinkPage() {
  const { t, format } = useI18n();
  const { token } = useParams() as { token: string };
  const { file, organization } = useLoaderData<typeof clientLoader>();
  const [password, setPassword] = useState("");
  const [pass, setPass] = useState<string | null>(file.password ? null : "");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => { document.title = file.name; }, [file.name]);
  const unlock = async () => {
    setBusy(true);
    setError(null);
    try {
      setPass((await api.post<{ pass: string }>(`/links/${token}/unlock`, { password })).pass);
    } catch (err) {
      const code = err instanceof ApiError ? err.code : "network";
      setError(t(`link.error.${["wrong_password", "link_locked"].includes(code) ? code : "other"}`));
    } finally { setBusy(false); }
  };
  return (
    <Frame org={organization}>
      <form noValidate onSubmit={(e) => { e.preventDefault(); void unlock(); }} className="flex w-full max-w-460 flex-col items-center gap-16 rounded-2xl bg-surface p-32 text-center shadow-dialog">
        <FileIcon item={{ kind: "file", mime: file.mime }} size={96} />
        <div>
          <h1 dir="auto" className="break-words text-section">{file.name}</h1>
          <p className="text-small text-muted">
            {file.expiresAt ? t("link.sharedUntil", { name: file.sharedBy, date: format.date(file.expiresAt) }) : t("link.sharedBy", { name: file.sharedBy })}
            {" \u00b7 "}{format.bytes(file.size)}
          </p>
        </div>
        {pass === null ? (
          <>
            <Field label={t("link.password")} error={error} className="w-full text-start">
              <PasswordInput autoFocus autoComplete="off" value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
            <Button type="submit" block loading={busy} disabled={!password}>{t("link.open")}</Button>
          </>
        ) : file.download ? (
          <a href={contentOf(token, pass)} download className="flex h-44 w-full items-center justify-center rounded-pill bg-ink text-small font-medium text-on-dark hover:bg-ink-2">{t("link.download")}</a>
        ) : <p className="text-small text-muted">{t("link.noDownload")}</p>}
      </form>
    </Frame>
  );
}

export function ErrorBoundary() {
  const { t } = useI18n();
  const error = useRouteError();
  const code = error instanceof ApiError ? error.code : "";
  const [art, key] = code === "link_ended" ? [denied, "ended"] : code === "app_off" ? [alert, "off"] : error instanceof ApiError && error.status === 404 ? [noResults, "gone"] : [alert, "other"];
  return (
    <Frame>
      <div className="w-full max-w-560 rounded-2xl bg-surface"><StateMessage art={art} title={t(`link.state.${key}`)}>{t(`link.state.${key}Hint`)}</StateMessage></div>
    </Frame>
  );
}
