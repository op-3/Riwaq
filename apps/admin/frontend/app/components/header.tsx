import type { ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Icon, Menu } from "@riwaq/ui";
import { signOut } from "../lib/api";
import { useMe } from "../lib/me";
import { NotificationBell } from "./notifications";

export function Header({ children }: { children: ReactNode }) {
  const { t, lang, setLang } = useI18n();
  const me = useMe();
  return (
    <header className="mb-18 flex min-h-40 items-center justify-between gap-16">
      {children}
      <div className="flex shrink-0 items-center gap-8">
      <NotificationBell />
      <Menu label={`${t("shell.account")}: ${me.name}`} triggerClassName="flex h-40 max-w-220 shrink-0 items-center gap-8 rounded-pill bg-ink ps-4 pe-14 text-small text-on-dark"
        trigger={<><Avatar name={me.name} size={32} /><span className="truncate max-md:hidden"><bdi>{me.name}</bdi></span><Icon name="chevron-down" size={14} className="text-on-dark-muted" /></>}
        items={[
          { label: lang === "ar" ? "English" : "العربية", icon: "languages", onSelect: () => setLang(lang === "ar" ? "en" : "ar") },
          "separator",
          { label: t("shell.signOut"), icon: "log-out", onSelect: () => void signOut() },
        ]} />
      </div>
    </header>
  );
}
