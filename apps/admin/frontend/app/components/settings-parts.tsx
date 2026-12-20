import type { ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { Tabs } from "@riwaq/ui";

export function SettingsTabs({ actions }: { actions?: ReactNode }) {
  const { t } = useI18n();
  return <Tabs label={t("settings.title")} actions={actions} items={[{ to: "/settings/domains", label: t("domains.title") }, { to: "/settings/notifications", label: t("notices.title") }, { to: "/settings/email", label: t("settings.email") }, { to: "/settings/integrations", label: t("hooks.title") }, { to: "/settings/api-keys", label: t("keys.title") }, { to: "/settings/about", label: t("about.title") }]} />;
}
