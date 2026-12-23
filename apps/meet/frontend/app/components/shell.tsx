import meetIcon from "@riwaq/assets/brand/app-icons/meet.svg";
import portalIcon from "@riwaq/assets/brand/app-icons/portal.svg";
import mark from "@riwaq/assets/brand/logo/riwaq-mark-light.svg";
import type { ReactNode } from "react";
import { NavLink } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Icon, Menu, type IconName } from "@riwaq/ui";
import { signOut, type Me } from "../lib/api";

const NAV: { to: string; icon: IconName; key: string; end?: boolean }[] = [
  { to: "/", icon: "house", key: "home", end: true },
  { to: "/upcoming", icon: "calendar", key: "upcoming" },
  { to: "/history", icon: "history", key: "history" },
  { to: "/recordings", icon: "file-video", key: "recordings" },
  { to: "/settings", icon: "settings", key: "settings" },
];

/** The dark rail: Riwaq, this app, the other apps (in Portal), and the account. */
export function Rail({ me }: { me: Me }) {
  const { t, lang, setLang } = useI18n();
  const other = lang === "ar" ? "en" : "ar";
  return (
    <nav aria-label={t("nav.apps")} className="sticky top-0 hidden h-dvh w-84 shrink-0 flex-col items-center gap-12 py-24 md:flex">
      <a href={me.portal} aria-label={t("nav.portal")} className="mb-24 flex size-48 items-center justify-center"><img src={mark} alt="" width={40} height={40} /></a>
      <span aria-current="page" title={t("brand.meet")} className="flex size-60 items-center justify-center rounded-lg bg-ink-2"><img src={meetIcon} alt="" width={44} height={44} /></span>
      <a href={me.portal} aria-label={t("nav.allApps")} title={t("nav.allApps")} className="flex size-60 items-center justify-center rounded-lg hover:bg-ink-2"><img src={portalIcon} alt="" width={44} height={44} /></a>
      <div className="mt-auto">
        <Menu label={`${t("menu.account")}: ${me.name}`} className="min-w-240" triggerClassName="flex size-52 items-center justify-center rounded-pill"
          trigger={<Avatar name={me.name} size={44} />}
          items={[
            { label: `${t("menu.language")}: ${t(`langName.${other}`)}`, icon: "languages", onSelect: () => setLang(other) },
            "separator",
            { label: t("menu.signOut"), icon: "log-out", onSelect: () => void signOut() },
          ]} />
      </div>
    </nav>
  );
}

export type NewActions = { now: () => void; schedule: () => void; later: () => void };

/** The light sidebar: the app, New meeting, and the places. */
export function Sidebar({ me, actions }: { me: Me; actions: NewActions }) {
  const { t } = useI18n();
  return (
    <aside className="sticky top-12 hidden h-[calc(100dvh-24px)] w-232 shrink-0 flex-col gap-18 rounded-s-shell bg-surface px-16 pt-20 pb-16 md:flex">
      <div className="flex items-center gap-10 px-4"><img src={meetIcon} alt="" width={34} height={34} /><span className="text-section">{t("brand.meet")}</span></div>
      {me.may.create && <NewMenu actions={actions} />}
      <nav aria-label={t("nav.places")}>
        <ul className="flex flex-col gap-4">
          {NAV.map((n) => (
            <li key={n.to}>
              <NavLink to={n.to} end={n.end} className="flex h-42 items-center gap-12 rounded-pill px-14 text-body hover:bg-canvas aria-[current=page]:bg-ink aria-[current=page]:text-on-dark">
                <Icon name={n.icon} />{t(`nav.${n.key}`)}
              </NavLink>
            </li>
          ))}
        </ul>
      </nav>
    </aside>
  );
}

export function NewMenu({ actions, trigger, triggerClassName }: { actions: NewActions; trigger?: ReactNode; triggerClassName?: string }) {
  const { t } = useI18n();
  return (
    <Menu label={t("new.label")} className="min-w-240"
      triggerClassName={triggerClassName ?? "flex h-38 w-full items-center justify-center gap-8 rounded-pill bg-ink px-16 text-small font-medium text-on-dark hover:bg-ink-2"}
      trigger={trigger ?? t("new.label")}
      items={[
        { label: t("new.now"), icon: "video", onSelect: actions.now },
        { label: t("new.schedule"), icon: "calendar-plus", onSelect: actions.schedule },
        { label: t("new.later"), icon: "link", onSelect: actions.later },
      ]} />
  );
}

/** On phones: the places at the bottom, with New meeting in the middle. */
export function MobileBar({ me, actions }: { me: Me; actions: NewActions }) {
  const { t } = useI18n();
  const look = "group flex flex-1 flex-col items-center gap-4 text-rail text-on-dark-muted aria-[current=page]:text-on-dark";
  const tab = (to: string, icon: IconName, label: string, end?: boolean) => (
    <NavLink to={to} end={end} className={look}>
      <span className="flex h-30 w-52 items-center justify-center rounded-pill group-aria-[current=page]:bg-lav group-aria-[current=page]:text-ink"><Icon name={icon} /></span>{label}
    </NavLink>
  );
  return (
    <nav aria-label={t("nav.places")} className="fixed inset-x-12 bottom-[calc(12px+env(safe-area-inset-bottom))] z-30 flex h-72 items-center rounded-shell bg-ink px-8 md:hidden">
      {tab("/", "house", t("nav.home"), true)}
      {tab("/upcoming", "calendar", t("nav.upcoming"))}
      {me.may.create && <NewMenu actions={actions} triggerClassName="flex size-56 items-center justify-center rounded-pill bg-lav-deep text-ink" trigger={<Icon name="plus" size={24} label={t("new.label")} />} />}
      {tab("/history", "history", t("nav.history"))}
      {tab("/settings", "settings", t("nav.settings"))}
    </nav>
  );
}
