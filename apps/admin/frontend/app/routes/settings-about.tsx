import { useI18n } from "@riwaq/i18n";
import lockupAr from "@riwaq/assets/brand/logo/riwaq-lockup-ar.svg";
import lockupEn from "@riwaq/assets/brand/logo/riwaq-lockup-en.svg";
import { Button, Card, DataList, PageTitle, useToast } from "@riwaq/ui";
import { Header } from "../components/header";
import { SettingsTabs } from "../components/settings-parts";
import { api, type System } from "../lib/api";
import type { Route } from "./+types/settings-about";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return api.get<System>("/system", undefined, request.signal);
}

export default function SettingsAbout({ loaderData: s }: Route.ComponentProps) {
  const { t, format, lang } = useI18n();
  const toast = useToast();
  // The same facts in plain English, for a support request.
  const details = [`Riwaq Admin ${s.version}`, `PostgreSQL ${s.database}`, `${s.runtime} ${s.platform}`, `Processors: ${s.processors}`, `Started: ${s.startedAt}`, `License: ${s.license}`].join("\n");
  const copy = async () => {
    try { await navigator.clipboard.writeText(details); toast({ text: t("idp.copied") }); } catch { toast({ tone: "bad", text: t("idp.copyFailed") }); }
  };
  return (
    <>
      <title>{`${t("about.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("settings.title")} /></Header>
      <SettingsTabs actions={<Button kind="secondary" icon="copy" onClick={copy}>{t("about.copy")}</Button>} />
      <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.9fr)]">
        <section className="rounded-lg bg-lav p-28">
          <img src={lang === "ar" ? lockupAr : lockupEn} alt={lang === "ar" ? "رِواق" : "Riwaq"} className="h-56 w-auto" />
          <p className="mt-16">{t("about.tagline")}</p>
        </section>
        <Card>
          <DataList rows={[
            [t("about.version"), s.version],
            [t("about.database"), `PostgreSQL ${s.database}`],
            [t("about.runtime"), `${s.runtime}, ${s.platform}`],
            [t("about.processors"), format.number(s.processors)],
            [t("about.started"), format.dateTime(s.startedAt)],
            [t("about.license"), s.license],
          ]} />
          <p className="mt-16 border-t border-line pt-14 text-small text-muted">{t("about.figures")}</p>
        </Card>
      </div>
    </>
  );
}
