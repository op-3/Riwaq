import type { ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { Badge, PageTitle, Tabs, type IconName } from "@riwaq/ui";
import type { InstalledApp } from "../lib/api";
import { Header } from "./header";

export const APP_ICON: Record<string, IconName> = { admin: "layout-grid", sso: "key-round", portal: "layout-grid", drive: "hard-drive", meet: "video" };

export function useAppNames() {
  const { t } = useI18n();
  const known = (prefix: string, id: string) => { const key = `${prefix}.${id}`, text = t(key); return text === key ? null : text; };
  return {
    /** Riwaq's own products are named here; anything else shows the ID it was installed with. */
    app: (id: string) => known("iapp.names", id) ?? id,
    about: (id: string) => known("iapp.about", id),
    need: (id: string) => known("iapp.needs", id) ?? known("iapp.names", id) ?? id,
  };
}

export function StateBadge({ state }: { state: InstalledApp["state"] }) {
  const { t } = useI18n();
  return <Badge tone={state === "on" ? "ok" : state === "off" ? "neutral" : "warn"}>{t(`iapp.state.${state}`)}</Badge>;
}

/** The Apps section's title and its two tabs: what is installed, and what can be installed. */
export function AppsTop({ actions }: { actions?: ReactNode }) {
  const { t } = useI18n();
  return (
    <>
      <Header><PageTitle title={t("iapp.title")} /></Header>
      <Tabs label={t("iapp.title")} actions={actions} items={[{ to: "/apps", label: t("iapp.installedTab"), end: true }, { to: "/apps/center", label: t("center.title") }]} />
    </>
  );
}

/** Title, state and tabs of one app. Riwaq's core services have no access list: there is nothing to choose. */
export function AppHead({ app, actions }: { app: InstalledApp; actions?: ReactNode }) {
  const { t } = useI18n();
  const names = useAppNames();
  return (
    <>
      <title>{`${names.app(app.id)} · Riwaq Admin`}</title>
      <Header><PageTitle title={<bdi>{names.app(app.id)}</bdi>} parent={{ to: "/apps", label: t("iapp.title") }} badge={<StateBadge state={app.state} />} /></Header>
      <Tabs label={names.app(app.id)} actions={actions} items={[{ to: `/apps/${app.id}`, label: t("iapp.overview"), end: true }, ...(app.core ? [] : [{ to: `/apps/${app.id}/access`, label: t("iapp.access") }])]} />
    </>
  );
}
