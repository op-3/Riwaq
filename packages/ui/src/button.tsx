import type { ButtonHTMLAttributes, ReactNode } from "react";
import { Link } from "react-router";
import { cx } from "./cx";
import { Icon, Spinner, type IconName } from "./icon";

type Kind = "primary" | "secondary" | "accent" | "ghost" | "danger";
const KIND: Record<Kind, string> = {
  primary: "bg-ink text-on-dark hover:bg-ink-2",
  secondary: "bg-surface text-text ring-1 ring-inset ring-line-2 hover:bg-subtle",
  accent: "bg-lav text-text hover:bg-lav-deep",
  ghost: "text-text hover:bg-subtle",
  danger: "bg-bad text-on-dark hover:bg-bad-dot",
};
const buttonClass = (kind: Kind, block?: boolean, className?: string) =>
  cx("inline-flex h-38 shrink-0 items-center justify-center gap-8 rounded-pill px-16 text-small font-medium whitespace-nowrap transition-colors",
    "disabled:opacity-45 aria-disabled:opacity-45", KIND[kind], block && "w-full", className);

type Common = { kind?: Kind; icon?: IconName; block?: boolean };

export function Button({ kind = "primary", icon, block, loading, className, children, disabled, type = "button", ...rest }:
  Common & { loading?: boolean } & ButtonHTMLAttributes<HTMLButtonElement>) {
  return (
    <button {...rest} type={type} disabled={disabled || loading} aria-busy={loading || undefined} data-autofocus={rest.autoFocus || undefined} className={buttonClass(kind, block, className)}>
      {loading ? <Spinner /> : icon && <Icon name={icon} size={16} />}
      {children}
    </button>
  );
}

export function ButtonLink({ kind = "primary", icon, block, className, to, children, external }:
  Common & { to: string; className?: string; children: ReactNode; external?: boolean }) {
  const inner = <>{icon && <Icon name={icon} size={16} />}{children}</>;
  return external
    ? <a href={to} className={buttonClass(kind, block, className)}>{inner}</a>
    : <Link to={to} className={buttonClass(kind, block, className)}>{inner}</Link>;
}

type IconKind = "solid" | "outline" | "dark" | "ghost" | "accent";
const ICON_KIND: Record<IconKind, string> = {
  solid: "bg-surface hover:bg-lav-soft",
  outline: "bg-surface ring-1 ring-inset ring-line hover:bg-lav-soft",
  dark: "bg-ink text-on-dark hover:bg-ink-3",
  ghost: "hover:bg-lav-soft",
  accent: "bg-lav hover:bg-lav-soft",
};

export function IconButton({ icon, label, kind = "solid", size = 36, className, type = "button", ...rest }:
  { icon: IconName; label: string; kind?: IconKind; size?: number } & ButtonHTMLAttributes<HTMLButtonElement>) {
  return (
    <button {...rest} type={type} aria-label={label} title={label} style={{ width: size, height: size }}
      className={cx("touch-target inline-flex shrink-0 items-center justify-center rounded-pill transition-colors disabled:opacity-45", ICON_KIND[kind], className)}>
      <Icon name={icon} size={18} />
    </button>
  );
}

/** Violet text link with the design's trailing chevron. */
export function MoreLink({ to, onClick, children }: { to?: string; onClick?: () => void; children: ReactNode }) {
  const cls = "inline-flex items-center gap-6 rounded-xs text-small font-medium text-violet hover:underline";
  const inner = <>{children}<Icon name="chevron-right" size={14} /></>;
  return to ? <Link to={to} className={cls}>{inner}</Link> : <button type="button" onClick={onClick} className={cls}>{inner}</button>;
}
