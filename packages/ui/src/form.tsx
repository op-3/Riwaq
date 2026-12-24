import { createContext, useContext, useId, useState, type InputHTMLAttributes, type ReactNode, type Ref, type SelectHTMLAttributes, type TextareaHTMLAttributes } from "react";
import { useI18n } from "@riwaq/i18n";
import { cx } from "./cx";
import { Icon, type IconName } from "./icon";

type FieldState = { id: string; describedBy?: string; invalid: boolean };
const FieldContext = createContext<FieldState | null>(null);

export function Field({ label, hint, error, ok, children, className }: { label: string; hint?: ReactNode; error?: string | null; ok?: boolean; children: ReactNode; className?: string }) {
  const id = useId();
  const note = error ?? hint;
  return (
    <div className={cx("flex min-w-0 flex-col gap-6", className)}>
      <label htmlFor={id} className="text-small text-muted">{label}</label>
      <FieldContext value={{ id, describedBy: note ? `${id}-note` : undefined, invalid: Boolean(error) }}>
        <div className="relative">{children}{(error || ok) && <Icon name={error ? "circle-alert" : "circle-check"} size={18} className={cx("pointer-events-none absolute end-12 top-12", error ? "text-bad" : "text-ok")} />}</div>
      </FieldContext>
      {note && <p id={`${id}-note`} className={cx("text-caption", error ? "text-bad" : "text-muted")}>{note}</p>}
    </div>
  );
}

function useFieldProps() {
  const f = useContext(FieldContext);
  return f ? { id: f.id, "aria-describedby": f.describedBy, "aria-invalid": f.invalid || undefined } : {};
}

const control = "h-42 w-full rounded-md bg-surface px-12 text-small ring-1 ring-inset ring-line-2 transition-shadow focus:outline-none focus:ring-2 focus:ring-lav-deep aria-invalid:ring-bad-dot disabled:bg-canvas disabled:text-muted";

/** `ltr` is for addresses, keys and codes, which keep their own direction in Arabic. */
export function TextInput({ ltr, className, ref, ...rest }: { ltr?: boolean; ref?: Ref<HTMLInputElement> } & InputHTMLAttributes<HTMLInputElement>) {
  return <input ref={ref} {...useFieldProps()} {...rest} data-autofocus={rest.autoFocus || undefined} dir={ltr ? "ltr" : rest.dir ?? "auto"} className={cx(control, ltr && "rtl:text-right", className)} />;
}

export function TextArea({ className, ref, ...rest }: { ref?: Ref<HTMLTextAreaElement> } & TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return <textarea ref={ref} {...useFieldProps()} dir="auto" rows={4} {...rest} data-autofocus={rest.autoFocus || undefined} className={cx(control, "h-auto py-10", className)} />;
}

export function PasswordInput(props: InputHTMLAttributes<HTMLInputElement>) {
  const [visible, setVisible] = useState(false);
  const { t } = useI18n();
  return (
    <>
      <input {...useFieldProps()} {...props} type={visible ? "text" : "password"} dir="ltr" className={cx(control, "pe-44 rtl:pe-12 rtl:ps-44 rtl:text-right")} />
      <button type="button" aria-pressed={visible} aria-label={t("ui.showPassword")} onClick={() => setVisible(!visible)} className="absolute end-4 top-4 flex size-34 items-center justify-center rounded-sm text-muted">
        <Icon name={visible ? "eye-off" : "eye"} />
      </button>
    </>
  );
}

export type Option = { value: string; label: string; disabled?: boolean };
export function Select({ options, className, ...rest }: { options: Option[] } & SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <span className="relative block">
      <select {...useFieldProps()} {...rest} className={cx(control, "appearance-none truncate pe-36", className)}>
        {options.map((o) => <option key={o.value} value={o.value} disabled={o.disabled}>{o.label}</option>)}
      </select>
      <Icon name="chevron-down" size={16} className="pointer-events-none absolute end-12 top-13 text-muted" />
    </span>
  );
}

/** Pill filter such as "Status: all". */
export function FilterSelect({ label, value, options, onChange }: { label: string; value: string; options: Option[]; onChange: (v: string) => void }) {
  return (
    <label className="relative inline-flex h-40 items-center gap-4 rounded-pill bg-surface ps-14 pe-34 text-small focus-within:ring-2 focus-within:ring-lav-deep">
      <span>{label}:</span>
      <span>{options.find((o) => o.value === value)?.label}</span>
      <select aria-label={label} value={value} onChange={(e) => onChange(e.target.value)} className="absolute inset-0 w-full opacity-0">
        {options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
      </select>
      <Icon name="chevron-down" size={14} className="pointer-events-none absolute end-14 text-muted" />
    </label>
  );
}

/** `inset` is for white surfaces, where the usual white field would be invisible. */
export function SearchInput({ label, className, inset, ...rest }: { label: string; inset?: boolean } & InputHTMLAttributes<HTMLInputElement>) {
  return (
    <label className={cx("flex h-40 items-center gap-10 rounded-pill px-14 focus-within:ring-2 focus-within:ring-inset focus-within:ring-lav-deep", inset ? "bg-canvas" : "bg-surface", className)}>
      <Icon name="search" className="text-muted" />
      <input type="search" aria-label={label} placeholder={label} dir="auto" {...rest} className="min-w-0 flex-1 bg-transparent text-small outline-none" />
    </label>
  );
}

export function Switch({ checked, onChange, label, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: string; disabled?: boolean }) {
  return (
    <button type="button" role="switch" aria-checked={checked} aria-label={label} disabled={disabled} onClick={() => onChange(!checked)}
      className={cx("relative h-24 w-40 shrink-0 rounded-pill p-3 transition-colors", disabled ? "bg-line" : checked ? "bg-ink" : "bg-line-2")}>
      <span className={cx("block size-18 rounded-pill transition-transform", checked ? "translate-x-16 bg-lav rtl:-translate-x-16" : "bg-surface")} />
    </button>
  );
}

export function Checkbox({ checked, mixed, onChange, label, hideLabel, disabled }: { checked: boolean; mixed?: boolean; onChange: (v: boolean) => void; label: ReactNode; hideLabel?: boolean; disabled?: boolean }) {
  return (
    <label className="inline-flex items-center gap-10 text-small">
      <span className="relative flex size-20 shrink-0">
        <input type="checkbox" checked={checked} disabled={disabled} ref={(el) => { if (el) el.indeterminate = Boolean(mixed); }} onChange={(e) => onChange(e.target.checked)}
          className="peer size-20 appearance-none rounded-xs bg-surface ring-1 ring-inset ring-line-2 checked:bg-ink checked:ring-ink indeterminate:bg-ink indeterminate:ring-ink disabled:opacity-45" />
        <Icon name={mixed ? "minus" : "check"} size={14} className={cx("pointer-events-none absolute inset-3 text-on-dark", !checked && !mixed && "invisible")} />
      </span>
      <span className={cx(hideLabel && "sr-only")}>{label}</span>
    </label>
  );
}

/** Radio shown as a bordered card, used where a choice needs an explanation. */
export function ChoiceCard({ name, checked, onChange, title, hint, icon, disabled }: { name: string; checked: boolean; onChange: () => void; title: ReactNode; hint?: ReactNode; icon?: IconName; disabled?: boolean }) {
  return (
    <label className={cx("flex items-start gap-12 rounded-lg p-16 ring-inset transition-colors has-focus-visible:outline-3 has-focus-visible:outline-lav-deep", checked ? "bg-lav-soft ring-2 ring-lav-deep" : "bg-surface ring-1 ring-line", disabled && "opacity-45")}>
      {icon && <Icon name={icon} size={20} />}
      <span className="min-w-0 flex-1"><span className="block text-small font-medium">{title}</span>{hint && <span className="block text-small text-muted">{hint}</span>}</span>
      <input type="radio" name={name} checked={checked} disabled={disabled} onChange={onChange} className={cx("size-20 shrink-0 appearance-none rounded-pill bg-surface outline-none", checked ? "border-6 border-ink" : "border-1 border-line-2")} />
    </label>
  );
}

export function Segmented<V extends string>({ label, value, options, onChange }: { label: string; value: V; options: { value: V; label: string }[]; onChange: (v: V) => void }) {
  return (
    <div role="group" aria-label={label} className="inline-flex shrink-0 rounded-pill bg-canvas p-2">
      {options.map((o) => (
        <button key={o.value} type="button" aria-pressed={o.value === value} onClick={() => onChange(o.value)}
          className={cx("h-28 rounded-pill px-12 text-caption transition-colors", o.value === value ? "bg-ink font-medium text-on-dark" : "text-muted hover:text-text")}>{o.label}</button>
      ))}
    </div>
  );
}
