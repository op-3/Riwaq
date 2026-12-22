import mark from "@riwaq/assets/brand/logo/riwaq-mark-light.svg";
import { Outlet, useRouteError } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Rail, Shell, type RailEntry } from "@riwaq/ui";
import { Problem } from "../components/problem";
import { passing } from "../components/monitoring-parts";
import { api, type Me } from "../lib/api";
import { useCan, useMe } from "../lib/me";
import type { Route } from "./+types/layout";

// While Admin restarts (an update, installing an app) a page that refreshes itself keeps the person it knew: only
// what is shown depends on it, the server decides every request. A failure that does not pass still shows.
let known: Me | null = null;

export async function clientLoader() {
  try {
    known = await api.get<Me>("/me");
    return known;
  } catch (error) {
    if (known && passing(error)) return known;
    throw error;
  }
}

// Permissions are read again after every change, because the change may have been to a role.
export const shouldRevalidate = ({ currentUrl, nextUrl }: { currentUrl: URL; nextUrl: URL }) => currentUrl.href === nextUrl.href;

export default function AppLayout(_: Route.ComponentProps) {
  return <Frame><Outlet /></Frame>;
}

/** Lists only the sections that exist and that this person may open. */
function Frame({ children }: { children: React.ReactNode }) {
  const { t } = useI18n();
  const can = useCan(), me = useMe();
  const items: RailEntry[] = [];
  items.push({ to: "/", icon: "layout-grid", label: t("nav.overview") });
  if (can("organization", "view")) items.push({ to: "/organization", icon: "building-2", label: t("nav.organization") });
  // The first tab that this person may open. Groups and roles belong to the same section.
  const section = (["people", "groups", "roles"] as const).find((a) => can(a, "view"));
  if (section) items.push({ to: `/${section}`, also: ["/people", "/groups", "/roles", "/reviews"], icon: "users", label: t("nav.people") });
  if (me.permissions.signin?.view === "all") items.push({ to: "/sign-in", icon: "key-round", label: t("nav.signIn") });
  if (can("apps", "view")) items.push({ to: "/apps", icon: "app-window", label: t("nav.apps") });
  // Monitoring opens on the first of its pages that this person may see. The server's pages need the whole installation.
  const monitoring = me.permissions.monitoring?.view === "all" ? "/monitoring" : can("audit", "view") ? "/audit" : me.permissions.logs?.view === "all" ? "/monitoring/logs" : me.permissions.agent?.view === "all" ? "/monitoring/agent" : null;
  if (me.permissions.drive?.view === "all") items.push({ to: "/drive", icon: "hard-drive", label: t("nav.drive") });
  if (me.permissions.meet?.view === "all") items.push({ to: "/meet", icon: "video", label: t("nav.meet") });
  if (monitoring) items.push({ to: monitoring, also: ["/monitoring", "/audit"], icon: "activity", label: t("nav.monitoring") });
  if (me.permissions.updates?.view === "all") items.push({ to: "/updates", icon: "package", label: t("nav.updates") });
  if (me.permissions.backup?.view === "all") items.push({ to: "/backup", icon: "archive", label: t("nav.backup") });
  if (me.permissions.security?.view === "all") items.push({ to: "/security", icon: "shield", label: t("nav.security") });
  if (can("settings", "view")) items.push({ to: "/settings/email", also: ["/settings"], icon: "settings", label: t("nav.settings") });
  return (
    <>
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:start-16 focus:top-16 focus:z-50 focus:rounded-pill focus:bg-lav focus:px-16 focus:py-10">{t("shell.skip")}</a>
      <Shell rail={<Rail logo={mark} home="/" label={t("shell.sections")} items={items} />}>{children}</Shell>
    </>
  );
}

export function ErrorBoundary() {
  return <main className="min-h-dvh bg-canvas"><Problem error={useRouteError()} /></main>;
}
