import type { ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { PageTitle, Tabs } from "@riwaq/ui";
import { useCan } from "../lib/me";
import { Header } from "./header";

/** The heading and tabs of the Security section. The change history is part of the audit log, so it needs that right. */
export function SecurityTop({ actions }: { actions?: ReactNode }) {
  const { t } = useI18n();
  const can = useCan();
  return (
    <>
      <Header><PageTitle title={t("nav.security")} /></Header>
      <Tabs label={t("nav.security")} actions={actions} items={[
        { to: "/security", label: t("security.overview"), end: true }, { to: "/security/alerts", label: t("alerts.title") }, { to: "/security/networks", label: t("networks.title") }, { to: "/security/authorities", label: t("authorities.title") },
        ...(can("audit", "view") ? [{ to: "/security/history", label: t("security.history") }] : []),
      ]} />
    </>
  );
}
