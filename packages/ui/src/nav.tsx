import drive from "@riwaq/assets/brand/app-icons/drive.svg";
import meet from "@riwaq/assets/brand/app-icons/meet.svg";
import portalIcon from "@riwaq/assets/brand/app-icons/portal.svg";
import { isValidElement, useEffect, useRef, useState, type ReactNode } from "react";
import { Link, NavLink, useLocation } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { IconButton } from "./button";
import { cx } from "./cx";
import { Icon, type IconName } from "./icon";

export type RailEntry = { to: string; icon: IconName; label: string; /** Other paths of the same section. */ also?: string[] };

/** The dark 84px rail. On phones it becomes a scrollable bar at the bottom. */
export function Rail({ logo, home, label, items }: { logo: string; home: string; label: string; items: RailEntry[] }) {
  const { pathname } = useLocation();
  const inside = (item: RailEntry) => [item.to, ...(item.also ?? [])].some((p) => pathname === p || (p !== home && pathname.startsWith(`${p}/`)));
  return (
    <nav aria-label={label} className="z-20 shrink-0 bg-ink max-md:fixed max-md:inset-x-0 max-md:bottom-0 max-md:overflow-x-auto max-md:pb-[env(safe-area-inset-bottom)] md:sticky md:top-0 md:h-dvh md:w-84 md:overflow-y-auto md:[scrollbar-width:none]">
      <Link to={home} aria-label="Riwaq" className="mx-auto mt-26 mb-20 hidden size-40 items-center justify-center rounded-md md:flex"><img src={logo} alt="" width={36} height={36} /></Link>
      <ul className="flex md:flex-col">
        {items.map((item) => (
          <li key={item.to} className="max-md:flex-1">
            <Link to={item.to} aria-current={inside(item) ? "page" : undefined} className="group relative flex h-62 w-84 flex-col items-center justify-center gap-4 text-rail text-on-dark-muted aria-[current=page]:text-on-dark max-md:w-full max-md:min-w-76">
              <span className="flex h-30 w-48 items-center justify-center rounded-pill transition-colors group-hover:bg-ink-2 group-aria-[current=page]:bg-lav group-aria-[current=page]:text-ink"><Icon name={item.icon} /></span>
              {item.label}
              <span aria-hidden className="absolute end-0 top-14 hidden h-22 w-4 rounded-s-pill bg-lav md:group-aria-[current=page]:block" />
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  );
}

export type AppLink = { id: string; url: string };
const APP_ICONS: Record<string, string> = { drive, meet };

/**
 * The apps in a product's dark rail: the one that is open, the others this person may open, and Portal. The server says
 * which; it is asked again when the person comes back to the page, so an app they were just given appears.
 */
export function AppLinks({ current, apps, portal, refresh }: { current: string; apps: AppLink[]; portal: string; refresh: () => Promise<AppLink[]> }) {
  const { t } = useI18n();
  const [others, setOthers] = useState(apps);
  const ask = useRef(refresh);
  useEffect(() => { ask.current = refresh; });
  useEffect(() => {
    // Without an answer the rail keeps what it had; the page itself reports a lost connection or session.
    const back = () => { if (document.visibilityState === "visible") ask.current().then(setOthers, () => {}); };
    document.addEventListener("visibilitychange", back);
    return () => document.removeEventListener("visibilitychange", back);
  }, []);
  // An app this version does not know by name is shown by its ID, with a plain icon.
  const name = (id: string) => { const text = t(`ui.apps.${id}`); return text === `ui.apps.${id}` ? id : text; };
  const icon = (id: string) => (APP_ICONS[id] ? <img src={APP_ICONS[id]} alt="" width={44} height={44} /> : <Icon name="app-window" size={24} />);
  const link = "flex size-60 shrink-0 items-center justify-center rounded-lg text-on-dark hover:bg-ink-2";
  return (
    <>
      <span aria-current="page" title={name(current)} className="flex size-60 shrink-0 items-center justify-center rounded-lg bg-ink-2">{icon(current)}</span>
      {others.map((a) => <a key={a.id} href={a.url} aria-label={name(a.id)} title={name(a.id)} className={link}>{icon(a.id)}</a>)}
      <a href={portal} aria-label={t("ui.allApps")} title={t("ui.allApps")} className={link}><img src={portalIcon} alt="" width={44} height={44} /></a>
    </>
  );
}

/** Dark frame with the rounded light workspace inside it. */
export function Shell({ rail, children }: { rail: ReactNode; children: ReactNode }) {
  return (
    <div className="flex min-h-dvh bg-ink">
      {rail}
      <main id="main" className="min-w-0 flex-1 bg-canvas px-16 pt-16 pb-84 md:my-12 md:me-12 md:rounded-shell md:px-26 md:pt-20 md:pb-26">{children}</main>
    </div>
  );
}

export function Tabs({ label, items, actions }: { label: string; items: { to: string; label: string; end?: boolean }[]; actions?: ReactNode }) {
  const bar = useRef<HTMLElement>(null);
  const { pathname } = useLocation();
  useEffect(() => { bar.current?.querySelector("[aria-current=page]")?.scrollIntoView({ inline: "nearest", block: "nearest" }); }, [pathname]); // Newer browsers return a promise, which must not become the clean-up.
  return (
    <div className="mb-18 flex min-h-38 flex-wrap items-center justify-between gap-12">
      <nav ref={bar} aria-label={label} className="flex max-w-full overflow-x-auto [scrollbar-width:none]">
        {items.map((item) => (
          <NavLink key={item.to} to={item.to} end={item.end}
            className="inline-flex h-34 shrink-0 items-center rounded-pill px-14 text-small text-muted transition-colors hover:bg-surface aria-[current=page]:bg-ink aria-[current=page]:font-medium aria-[current=page]:text-on-dark">{item.label}</NavLink>
        ))}
      </nav>
      {actions && <div className="flex flex-wrap items-center gap-8">{actions}</div>}
    </div>
  );
}

/** Small parent link above a detail page's title. */
export function PageTitle({ title, parent, badge }: { title: ReactNode; parent?: { to: string; label: string }; badge?: ReactNode }) {
  // dir="auto" does not look inside a <bdi>, and would then cut an Arabic name at its beginning; the heading isolates it itself.
  const name = isValidElement<{ children?: ReactNode }>(title) && title.type === "bdi" ? title.props.children : title;
  return (
    <div className="min-w-0">
      {parent && <Link to={parent.to} className="inline-flex items-center gap-6 text-caption text-muted hover:text-text">{parent.label}<Icon name="chevron-right" size={12} /></Link>}
      <div className="flex min-w-0 items-center gap-12">{/* The name decides at which end it is cut off, the page on which side it stands. */}<h1 dir="auto" className="truncate text-page [html[dir=ltr]_&]:text-left [html[dir=rtl]_&]:text-right">{name}</h1>{badge}</div>
    </div>
  );
}

export function Pagination({ page, pageSize, total, summary, onPage }: { page: number; pageSize: number; total: number; summary: (from: number, to: number) => string; onPage: (page: number) => void }) {
  const { t, format } = useI18n();
  const pages = Math.max(1, Math.ceil(total / pageSize));
  const first = Math.min(Math.max(1, page - 1), Math.max(1, pages - 2));
  const visible = [first, first + 1, first + 2].filter((p) => p <= pages);
  if (total === 0) return null;
  return (
    <div className="mt-14 flex items-center justify-between gap-12">
      <p className="text-small text-muted">{summary((page - 1) * pageSize + 1, Math.min(total, page * pageSize))}</p>
      {pages > 1 && (
        <nav aria-label={t("ui.pages")} className="flex items-center gap-4">
          <IconButton icon="chevron-left" label={t("ui.previousPage")} disabled={page <= 1} onClick={() => onPage(page - 1)} />
          {visible.map((p) => (
            <button key={p} type="button" aria-current={p === page ? "page" : undefined} aria-label={t("ui.page", { page: p })} onClick={() => onPage(p)}
              className={cx("size-34 rounded-pill text-small", p === page ? "bg-ink font-medium text-on-dark" : "hover:bg-surface")}>{format.number(p)}</button>
          ))}
          <IconButton icon="chevron-right" label={t("ui.nextPage")} disabled={page >= pages} onClick={() => onPage(page + 1)} />
        </nav>
      )}
    </div>
  );
}
