import { createContext, useCallback, useContext, useEffect, useId, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { IconButton } from "./button";
import { cx } from "./cx";
import { IconTile } from "./display";
import { Icon, type IconName } from "./icon";

type ModalProps = { title: ReactNode; description?: ReactNode; onClose: () => void; onSubmit?: () => void; children?: ReactNode; footer?: ReactNode };

/** Native <dialog> gives the focus trap, Escape and the inert background. */
function Modal({ title, description, onClose, onSubmit, children, footer, className, lead }: ModalProps & { className: string; lead?: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  const { t } = useI18n();
  // Read while rendering, before a field inside takes the focus: focus goes back here on close.
  const [opener] = useState(() => (typeof document === "undefined" ? null : document.activeElement as HTMLElement | null));
  useEffect(() => {
    const dialog = ref.current!;
    if (!dialog.open) dialog.showModal();
    // Nothing in a closed dialog can take the focus, so autoFocus did nothing as it mounted. The shared controls mark
    // themselves, and the dialog focuses the one marked once it is open; otherwise the browser picks the first control.
    dialog.querySelector<HTMLElement>("[data-autofocus]")?.focus();
    return () => { dialog.close(); opener?.focus?.(); };
  }, [opener]);
  // A form only when it has something to send: panels opened in a dialog bring forms of their own.
  const Body = onSubmit ? "form" : "div";
  const submit = (e: FormEvent) => { e.preventDefault(); onSubmit?.(); };
  return (
    <dialog ref={ref} aria-labelledby={id} onCancel={(e) => { e.preventDefault(); onClose(); }}
      onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }} className={cx("bg-surface text-text shadow-dialog", className)}>
      <Body {...(onSubmit ? { noValidate: true, onSubmit: submit } : {})} className="flex h-full max-h-[inherit] flex-col">
        <div className="px-24 pt-24">
          {lead}
          <div className="flex items-start justify-between gap-12">
            <h2 id={id} className="text-section">{title}</h2>
            <IconButton icon="x" label={t("ui.close")} kind="ghost" size={32} onClick={onClose} className="-me-6 -mt-2" />
          </div>
          {description && <div className="text-small text-muted">{description}</div>}
        </div>
        {children && <div className="mt-16 flex min-h-0 flex-1 flex-col gap-16 overflow-y-auto px-24 py-2">{children}</div>}
        {footer && <div className="mt-auto flex flex-wrap items-center justify-end gap-8 px-24 pt-18 pb-24">{footer}</div>}
      </Body>
    </dialog>
  );
}

export function Dialog({ tone, icon, width = 480, ...rest }: ModalProps & { tone?: "warn" | "bad" | "lav"; icon?: IconName; width?: 440 | 480 | 520 | 560 | 720 }) {
  const w = { 440: "md:w-440", 480: "md:w-480", 520: "md:w-520", 560: "md:w-560", 720: "md:w-720" }[width];
  return <Modal {...rest} lead={icon && <div className="mb-18"><IconTile icon={icon} tone={tone} size={48} /></div>}
    className={cx("m-auto max-h-[calc(100dvh-48px)] w-[calc(100vw-32px)] rounded-xl max-md:mb-0 max-md:w-screen max-md:rounded-b-none", w)} />;
}

export function Drawer(props: ModalProps) {
  return <Modal {...props} className="my-0 ms-auto me-0 h-dvh max-h-dvh w-screen md:my-12 md:me-12 md:h-[calc(100dvh-24px)] md:w-500 md:rounded-2xl" />;
}

export type MenuItem = { label: string; icon?: IconName; onSelect: () => void; danger?: boolean; disabled?: boolean } | "separator";

/** Menu button. Arrow keys, Home, End and Escape follow the ARIA menu pattern. */
export function Menu({ label, trigger, items, className, triggerClassName }: { label: string; trigger?: ReactNode; items: MenuItem[]; className?: string; triggerClassName?: string }) {
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);

  const show = () => {
    const el = menu.current!, r = button.current!.getBoundingClientRect();
    el.showPopover();
    const w = el.offsetWidth, h = el.offsetHeight;
    const rtl = document.documentElement.dir === "rtl";
    el.style.left = `${Math.min(Math.max(8, rtl ? r.left : r.right - w), innerWidth - w - 8)}px`;
    el.style.top = `${r.bottom + 6 + h > innerHeight ? Math.max(8, r.top - h - 6) : r.bottom + 6}px`;
    el.querySelector<HTMLElement>("[role=menuitem]:not(:disabled)")?.focus();
  };
  const move = (key: string) => {
    const all = [...menu.current!.querySelectorAll<HTMLElement>("[role=menuitem]:not(:disabled)")];
    const at = all.indexOf(document.activeElement as HTMLElement);
    const next = key === "Home" ? 0 : key === "End" ? all.length - 1 : (at + (key === "ArrowDown" ? 1 : -1) + all.length) % all.length;
    all[next]?.focus();
  };
  return (
    <>
      <button ref={button} type="button" aria-label={label} title={trigger ? undefined : label} aria-haspopup="menu" aria-expanded={open} aria-controls={id}
        onClick={(e) => { e.stopPropagation(); if (open) menu.current!.hidePopover(); else show(); }}
        className={triggerClassName ?? "touch-target inline-flex size-32 items-center justify-center rounded-pill hover:bg-lav-soft"}>
        {trigger ?? <Icon name="ellipsis" />}
      </button>
      <div ref={menu} id={id} popover="auto" role="menu" aria-label={label} onToggle={(e) => setOpen(e.newState === "open")}
        onKeyDown={(e) => {
          if (["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) { e.preventDefault(); move(e.key); }
          if (e.key === "Tab") menu.current!.hidePopover();
        }}
        className={cx("fixed min-w-220 rounded-lg bg-surface p-6 text-text shadow-popover", className)}>
        {items.map((item, i) => item === "separator"
          ? <div key={i} role="separator" className="mx-8 my-6 h-1 bg-line" />
          : (
            <button key={i} type="button" role="menuitem" tabIndex={-1} disabled={item.disabled}
              onClick={(e) => { e.stopPropagation(); menu.current!.hidePopover(); button.current?.focus(); item.onSelect(); }}
              className={cx("flex h-36 w-full items-center gap-12 rounded-sm px-10 text-start text-small hover:bg-canvas focus:bg-canvas focus:outline-none disabled:opacity-45", item.danger && "text-bad")}>
              {item.icon && <Icon name={item.icon} size={16} />}{item.label}
            </button>
          ))}
      </div>
    </>
  );
}

type ToastInput = { tone?: "ok" | "info" | "bad"; text: string; action?: { label: string; run: () => void } };
const ToastContext = createContext<(toast: ToastInput) => void>(() => {});
export const useToast = () => useContext(ToastContext);

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<(ToastInput & { id: number })[]>([]);
  const next = useRef(0);
  const { t } = useI18n();
  const close = useCallback((id: number) => setToasts((all) => all.filter((x) => x.id !== id)), []);
  const push = useCallback((toast: ToastInput) => {
    const id = next.current++;
    setToasts((all) => [...all.slice(-2), { ...toast, id }]);
    setTimeout(() => close(id), toast.action || toast.tone === "bad" ? 10_000 : 5000);
  }, [close]);
  const icons = useMemo(() => ({ ok: "circle-check", info: "info", bad: "circle-alert" }) as const, []);
  return (
    <ToastContext value={push}>
      {children}
      <div aria-live="polite" className="pointer-events-none fixed inset-x-0 bottom-28 z-50 max-md:bottom-[calc(74px+env(safe-area-inset-bottom))] flex flex-col items-center gap-8 px-16">
        {toasts.map((x) => (
          <div key={x.id} role={x.tone === "bad" ? "alert" : "status"} className="pointer-events-auto flex min-h-48 max-w-full items-center gap-12 rounded-pill bg-ink ps-18 pe-8 text-small text-on-dark shadow-popover">
            <Icon name={icons[x.tone ?? "ok"]} className={x.tone === "bad" ? "text-pink" : "text-lav-deep"} />
            <span dir="auto" className="min-w-0 py-8">{x.text}</span>
            {x.action && <button type="button" onClick={() => { x.action!.run(); close(x.id); }} className="h-32 rounded-pill bg-lav px-14 font-medium text-ink">{x.action.label}</button>}
            <IconButton icon="x" label={t("ui.close")} kind="dark" size={32} onClick={() => close(x.id)} />
          </div>
        ))}
      </div>
    </ToastContext>
  );
}
