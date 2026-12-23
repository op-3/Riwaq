import driveIcon from "@riwaq/assets/brand/app-icons/drive.svg";
import portalIcon from "@riwaq/assets/brand/app-icons/portal.svg";
import mark from "@riwaq/assets/brand/logo/riwaq-mark-light.svg";
import lavender from "@riwaq/assets/brand/folders/folder-lavender.svg";
import { useRef, type ReactNode } from "react";
import { Link, NavLink, useLocation } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Icon, Menu, cx, type IconName } from "@riwaq/ui";
import { signOut, type Me, type Storage } from "../lib/api";

const NAV: { to: string; icon: IconName; key: string; end?: boolean }[] = [
  { to: "/", icon: "house", key: "home", end: true },
  { to: "/my-drive", icon: "folder", key: "myDrive" },
  { to: "/drives", icon: "layers", key: "drives" },
  { to: "/shared", icon: "users", key: "shared" },
  { to: "/recent", icon: "clock", key: "recent" },
  { to: "/starred", icon: "star", key: "starred" },
  { to: "/trash", icon: "trash-2", key: "trash" },
  { to: "/storage", icon: "hard-drive", key: "storage" },
];

/** The dark rail: Riwaq, this app, the other apps (in Portal), and the account. */
export function Rail({ me }: { me: Me }) {
  const { t, lang, setLang } = useI18n();
  const other = lang === "ar" ? "en" : "ar";
  return (
    <nav aria-label={t("nav.apps")} className="sticky top-0 hidden h-dvh w-84 shrink-0 flex-col items-center gap-12 py-24 md:flex">
      <a href={me.portal} aria-label={t("nav.portal")} className="mb-24 flex size-48 items-center justify-center"><img src={mark} alt="" width={40} height={40} /></a>
      <span aria-current="page" title={t("brand.drive")} className="flex size-60 items-center justify-center rounded-lg bg-ink-2"><img src={driveIcon} alt="" width={44} height={44} /></span>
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

/** The light sidebar: the app, New and Upload, the places, and how much storage is used. */
export function Sidebar({ storage, onNewFolder, onUpload }: { storage: Storage | null; onNewFolder: () => void; onUpload: (folder: boolean) => void }) {
  const { t } = useI18n();
  return (
    <aside className="sticky top-12 hidden h-[calc(100dvh-24px)] w-232 shrink-0 flex-col gap-18 rounded-s-shell bg-surface px-16 pt-20 pb-16 md:flex">
      <div className="flex items-center gap-10 px-4"><img src={driveIcon} alt="" width={34} height={34} /><span className="text-section">{t("brand.drive")}</span></div>
      <div className="flex items-center gap-8">
        <NewMenu onNewFolder={onNewFolder} onUpload={onUpload} />
        <button type="button" aria-label={t("actions.uploadFiles")} title={t("actions.uploadFiles")} onClick={() => onUpload(false)}
          className="flex size-38 shrink-0 items-center justify-center rounded-pill bg-lav hover:bg-lav-deep"><Icon name="upload" /></button>
      </div>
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
      <div className="mt-auto"><StorageCard storage={storage} /></div>
    </aside>
  );
}

export function NewMenu({ onNewFolder, onUpload, trigger, triggerClassName }: { onNewFolder: () => void; onUpload: (folder: boolean) => void; trigger?: ReactNode; triggerClassName?: string }) {
  const { t } = useI18n();
  return (
    <Menu label={t("actions.new")} className="min-w-220"
      triggerClassName={triggerClassName ?? "flex h-38 flex-1 items-center justify-center gap-8 rounded-pill bg-ink px-16 text-small font-medium text-on-dark hover:bg-ink-2"}
      trigger={trigger ?? <><Icon name="plus" size={16} />{t("actions.new")}</>}
      items={[
        { label: t("actions.newFolder"), icon: "folder-plus", onSelect: onNewFolder },
        "separator",
        { label: t("actions.uploadFiles"), icon: "file-up", onSelect: () => onUpload(false) },
        { label: t("actions.uploadFolder"), icon: "folder-up", onSelect: () => onUpload(true) },
      ]} />
  );
}

/** Storage used in the person's My Drive, against their quota when they have one. */
export function StorageCard({ storage }: { storage: Storage | null }) {
  const { t, format } = useI18n();
  if (!storage) return null;
  const share = storage.quota ? Math.min(1, (storage.used + storage.reserved) / storage.quota) : null;
  return (
    <Link to="/storage" className="block rounded-lg bg-lav-soft p-14 hover:bg-lav">
      <div className="flex items-center justify-between"><img src={lavender} alt="" width={30} height={24} />{share !== null && <span className="text-small font-medium">{format.percent(share)}</span>}</div>
      {share !== null && <div className="mt-10 h-6 overflow-hidden rounded-pill bg-surface"><div className={cx("h-full rounded-pill", share >= 0.9 ? "bg-bad-dot" : "bg-ink")} style={{ inlineSize: `${share * 100}%` }} /></div>}
      <p className="mt-8 text-small">
        {storage.quota ? t("storage.usedOf", { used: format.bytes(storage.used), quota: format.bytes(storage.quota) }) : t("storage.used", { used: format.bytes(storage.used) })}
      </p>
    </Link>
  );
}

/** On phones: the places at the bottom, with New in the middle. */
export function MobileBar({ onNewFolder, onUpload }: { onNewFolder: () => void; onUpload: (folder: boolean) => void }) {
  const { t } = useI18n();
  const { pathname } = useLocation();
  const sharedHere = /^\/(drives|shared)(\/|$)/.test(pathname);
  const look = "group flex flex-1 flex-col items-center gap-4 text-rail text-on-dark-muted aria-[current=page]:text-on-dark";
  const inner = (icon: IconName, label: string) => <><span className="flex h-30 w-52 items-center justify-center rounded-pill group-aria-[current=page]:bg-lav group-aria-[current=page]:text-ink"><Icon name={icon} /></span>{label}</>;
  // `current` is for a tab that stands for several addresses.
  const tab = (to: string, icon: IconName, label: string, end?: boolean, current?: boolean) => current === undefined
    ? <NavLink to={to} end={end} className={look}>{inner(icon, label)}</NavLink>
    : <Link to={to} aria-current={current ? "page" : undefined} className={look}>{inner(icon, label)}</Link>;
  return (
    <nav aria-label={t("nav.places")} className="fixed inset-x-12 bottom-[calc(12px+env(safe-area-inset-bottom))] z-30 flex h-72 items-center rounded-shell bg-ink px-8 md:hidden">
      {tab("/", "house", t("nav.home"), true)}
      {tab("/my-drive", "folder", t("nav.files"))}
      <NewMenu onNewFolder={onNewFolder} onUpload={onUpload} triggerClassName="flex size-56 items-center justify-center rounded-pill bg-lav-deep text-ink"
        trigger={<Icon name="plus" size={24} />} />
      {tab("/drives", "users", t("nav.sharedShort"), false, sharedHere)}
      {tab("/storage", "user", t("nav.me"))}
    </nav>
  );
}

/** Hidden inputs that open the system's file picker, for files or a whole folder. */
export function useFilePicker(onFiles: (files: File[], folder: boolean) => void) {
  const files = useRef<HTMLInputElement>(null);
  const folder = useRef<HTMLInputElement>(null);
  const inputs = (
    <>
      <input ref={files} type="file" multiple hidden onChange={(e) => { onFiles([...(e.target.files ?? [])], false); e.target.value = ""; }} />
      <input ref={folder} type="file" multiple hidden {...{ webkitdirectory: "" }} onChange={(e) => { onFiles([...(e.target.files ?? [])], true); e.target.value = ""; }} />
    </>
  );
  return { inputs, open: (dir: boolean) => (dir ? folder : files).current?.click() };
}

/** On phones, Shared Drives and Shared with me are one place with two halves. */
export function SharedSwitch() {
  const { t } = useI18n();
  const half = (to: string, label: string) => (
    <NavLink to={to} className="flex h-44 flex-1 items-center justify-center rounded-pill text-small text-muted aria-[current=page]:bg-ink aria-[current=page]:text-on-dark">{label}</NavLink>
  );
  return <nav aria-label={t("nav.sharedShort")} className="mb-16 flex rounded-pill bg-surface p-4 md:hidden">{half("/drives", t("nav.drives"))}{half("/shared", t("nav.withMe"))}</nav>;
}
