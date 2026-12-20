import { useCallback, useEffect, useId, useRef, useState } from "react";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Icon, IconTile, type IconName } from "@riwaq/ui";
import { api, type NotificationPanel, type Notice } from "../lib/api";
import { useCan } from "../lib/me";

const ICON: Record<Notice["kind"], IconName> = { failed_signins: "shield-alert", account_locked: "lock", update_available: "package", update_failed: "package", update_rolled_back: "package", backup_failed: "archive", restore_failed: "archive" };

/** Where a notification is dealt with. */
function linkOf(n: Notice) {
  if (n.topic === "security") return `/security/alerts/${n.data.alertId}`;
  if (n.kind === "update_available") return "/updates";
  return `/${n.topic === "updates" ? "updates" : "backup"}/operations/${encodeURIComponent(n.data.ref)}`;
}

/** The bell in the header: how many notifications are unread, and the latest ones in a panel. */
export function NotificationBell() {
  const { t, format } = useI18n();
  const can = useCan();
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [data, setData] = useState<NotificationPanel | null>(null);

  const load = useCallback(() => api.get<NotificationPanel>("/notifications").then(setData).catch(() => undefined), []); // the bell stays as it was when offline
  useEffect(() => {
    void load();
    const timer = setInterval(() => void load(), 60_000);
    return () => clearInterval(timer);
  }, [load]);

  const show = () => {
    void load();
    const el = panel.current!, r = button.current!.getBoundingClientRect();
    el.showPopover();
    const w = el.offsetWidth, rtl = document.documentElement.dir === "rtl";
    el.style.left = `${Math.min(Math.max(8, rtl ? r.left : r.right - w), innerWidth - w - 8)}px`;
    el.style.top = `${r.bottom + 8}px`;
  };
  const close = () => panel.current?.hidePopover();
  const markRead = async () => { await api.post("/notifications/read", {}); await load(); };
  const unread = data?.unread ?? 0;
  const label = unread > 0 ? t("notices.unread", { count: unread }) : t("notices.title");
  return (
    <>
      <button ref={button} type="button" aria-label={label} title={t("notices.title")} aria-haspopup="dialog" aria-expanded={open} aria-controls={id}
        onClick={() => (open ? close() : show())} className="touch-target relative inline-flex size-40 shrink-0 items-center justify-center rounded-pill bg-surface hover:bg-lav-soft">
        <Icon name="bell" />
        {unread > 0 && <span aria-hidden="true" className="absolute end-9 top-9 size-8 rounded-pill bg-bad-dot ring-2 ring-surface" />}
      </button>
      <div ref={panel} id={id} popover="auto" role="dialog" aria-label={t("notices.title")} onToggle={(e) => setOpen(e.newState === "open")}
        className="fixed w-[min(400px,calc(100vw-16px))] rounded-xl bg-surface p-20 shadow-popover">
        <div className="mb-12 flex items-center justify-between gap-12">
          <h2 className="text-card">{t("notices.title")}</h2>
          {unread > 0 && <button type="button" onClick={() => void markRead()} className="rounded-sm text-small font-medium hover:underline">{t("notices.markRead")}</button>}
        </div>
        {!data || data.items.length === 0 ? <p className="py-24 text-center text-small text-muted">{t(data && data.topics.length === 0 ? "notices.noTopics" : "notices.none")}</p> : (
          <ul className="-mx-8 max-h-[min(420px,60dvh)] overflow-y-auto">
            {data.items.map((n) => (
              <li key={n.id}>
                <Link to={linkOf(n)} onClick={close} className="flex items-center gap-12 rounded-md p-8 hover:bg-canvas">
                  <IconTile icon={ICON[n.kind]} size={38} tone={n.unread ? "strong" : "neutral"} />
                  <span className="min-w-0 flex-1">
                    {n.topic === "security" ? <>
                      <span className={n.unread ? "block truncate text-small font-medium" : "block truncate text-small"}>{t(`notices.kinds.${n.kind}`)}: <bdi>{n.data.person}</bdi></span>
                      <span className="block truncate text-small text-muted">{t("notices.attempts", { count: n.data.count })}</span>
                    </> : <>
                      <span className={n.unread ? "block truncate text-small font-medium" : "block truncate text-small"}>{t(`notices.kinds.${n.kind}`, { version: n.data.version })}</span>
                      <span className="block truncate text-small text-muted">{n.kind === "update_available" ? t("notices.verified") : t("notices.code", { code: n.data.code })}</span>
                    </>}
                  </span>
                  <span className="shrink-0 text-caption text-muted">{format.when(new Date(n.createdAt))}</span>
                  {n.unread && <span className="sr-only">{t("notices.isUnread")}</span>}
                </Link>
              </li>
            ))}
          </ul>
        )}
        {can("settings", "view") && <div className="mt-12 border-t border-line pt-12"><Link to="/settings/notifications" onClick={close} className="inline-flex items-center gap-6 rounded-xs text-small font-medium text-violet hover:underline">{t("notices.settings")}<Icon name="chevron-right" size={14} /></Link></div>}
      </div>
    </>
  );
}
