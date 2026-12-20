import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, ButtonLink, Card, IconTile, PageTitle, Switch, TwoLine } from "@riwaq/ui";
import { Header } from "../components/header";
import { SettingsTabs } from "../components/settings-parts";
import { api, type MailSettings, type NotificationSettings } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/settings-notifications";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const [settings, mail] = await Promise.all([
    api.get<NotificationSettings>("/settings/notifications", undefined, request.signal),
    api.get<MailSettings>("/settings/mail", undefined, request.signal),
  ]);
  return { settings, mailReady: mail.configured };
}

const TOPICS = ["security", "updates", "backup"] as const;
const ICON = { security: "shield-alert", updates: "package", backup: "archive" } as const;

export default function Notifications({ loaderData: { settings, mailReady } }: Route.ComponentProps) {
  const { t } = useI18n();
  const change = useCan()("settings", "change");
  const { busy, run } = useAction();
  const [value, setValue] = useState(settings);
  const dirty = JSON.stringify(value) !== JSON.stringify(settings);
  return (
    <>
      <title>{`${t("notices.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("settings.title")} /></Header>
      <SettingsTabs actions={<>
        <ButtonLink kind="secondary" icon="history" to="/settings/notifications/history">{t("notices.history")}</ButtonLink>
        {change && <Button loading={busy} disabled={!dirty} onClick={() => void run(() => api.put("/settings/notifications", value), t("notices.saved"))}>{t("notices.save")}</Button>}
      </>} />
      {!mailReady && <div className="mb-16"><Alert tone="warn" title={t("notices.needsMail")} action={<ButtonLink kind="secondary" to="/settings/email">{t("notices.setUpMail")}</ButtonLink>} /></div>}
      <Card>
        <table className="w-full text-small">
          <thead>
            <tr className="text-start text-muted">
              <th className="pb-12 text-start font-normal max-md:w-full max-md:max-w-0">{t("notices.about")}</th>
              <th className="w-96 pb-12 text-start font-normal max-md:w-64 max-md:pe-8">{t("notices.inRiwaq")}</th>
              <th className="w-96 pb-12 text-start font-normal max-md:w-56">{t("notices.email")}</th>
              <th className="pb-12 text-start font-normal max-md:hidden">{t("notices.who")}</th>
            </tr>
          </thead>
          <tbody>
            {TOPICS.map((topic) => (
              <tr key={topic} className="border-t border-line">
                <td className="py-14 pe-12 max-md:w-full max-md:max-w-0">
                  <TwoLine lead={<IconTile icon={ICON[topic]} size={38} />} title={t(`notices.topics.${topic}`)} sub={<>{t(`notices.topicHints.${topic}`)}<span className="md:hidden"> · {t(`notices.whoMay.${topic}`)}</span></>} />
                </td>
                <td className="max-md:pe-8"><Switch label={t("notices.inRiwaqFor", { topic: t(`notices.topics.${topic}`) })} disabled={!change} checked={value[topic].inApp} onChange={(inApp) => setValue({ ...value, [topic]: { ...value[topic], inApp } })} /></td>
                <td><Switch label={t("notices.emailFor", { topic: t(`notices.topics.${topic}`) })} disabled={!change} checked={value[topic].email} onChange={(email) => setValue({ ...value, [topic]: { ...value[topic], email } })} /></td>
                <td className="max-md:hidden">{t(`notices.whoMay.${topic}`)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
      <p className="mt-16 text-small text-muted">{t("notices.notYet")}</p>
    </>
  );
}
