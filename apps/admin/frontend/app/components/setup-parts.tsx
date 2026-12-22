import mark from "@riwaq/assets/brand/logo/riwaq-mark-light.svg";
import { useState, type FormEvent, type ReactNode } from "react";
import { Link, useLocation, useNavigate, useRevalidator } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Icon, cx } from "@riwaq/ui";
import { stepsFor, type SetupState } from "../lib/setup";

/** The dark frame with the steps of setup on one side. */
export function SetupFrame({ state, children }: { state: SetupState; children: ReactNode }) {
  const { t } = useI18n();
  const { pathname } = useLocation();
  const steps = stepsFor(state);
  const here = steps.findIndex((s) => s.path === pathname);
  const installing = state.phase !== "collecting";
  return (
    <div className="flex min-h-dvh flex-col bg-ink md:flex-row">
      <nav aria-label={t("setup.steps")} className="flex shrink-0 flex-col px-16 pt-24 pb-16 text-on-dark md:sticky md:top-0 md:h-dvh md:w-280 md:px-26 md:pt-36">
        <div className="mb-24 flex items-center gap-12 px-4"><img src={mark} alt="" width={30} height={30} /><span className="text-section">{t("setup.title")}</span></div>
        <ol className="flex gap-4 overflow-x-auto md:flex-col md:overflow-visible">
          {steps.map((s, i) => {
            const done = installing || (here >= 0 && i < here);
            const current = i === here;
            const reachable = !installing; // every answer can be revisited until the install starts
            const body = (
              <>
                <span aria-hidden className="flex w-20 shrink-0 justify-center">{done ? <Icon name="check" size={16} /> : <span className={cx("size-6 rounded-pill", current ? "bg-lav" : "bg-ink-3")} />}</span>
                <span className="whitespace-nowrap">{t(`setup.step.${s.key}`)}</span>
              </>
            );
            const cls = cx("flex h-40 items-center gap-12 rounded-md px-10 text-small", current ? "bg-ink-2 font-medium text-on-dark" : done ? "text-on-dark" : "text-on-dark-muted");
            return (
              <li key={s.key}>
                {reachable && !current ? <Link to={s.path} className={cx(cls, "hover:bg-ink-2")}>{body}</Link> : <span aria-current={current ? "step" : undefined} className={cls}>{body}</span>}
              </li>
            );
          })}
        </ol>
        <p className="mt-auto hidden px-4 pt-24 text-caption text-on-dark-muted md:block">{t("setup.version", { version: state.version })}</p>
      </nav>
      <main id="main" className="min-w-0 flex-1 bg-canvas px-16 py-32 md:my-12 md:me-12 md:rounded-shell md:px-40">
        <div className="mx-auto flex min-h-full max-w-680 flex-col justify-center py-24">{children}</div>
      </main>
    </div>
  );
}

export function StepTitle({ title, sub }: { title: string; sub?: ReactNode }) {
  return (
    <div className="mb-24">
      <h1 className="text-display leading-tight">{title}</h1>
      {sub && <p className="mt-8 text-body text-muted">{sub}</p>}
    </div>
  );
}

export function Panel({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cx("rounded-2xl bg-surface p-24 md:p-36", className)}>{children}</div>;
}

/** Back and Continue under a step. */
export function StepActions({ back, children }: { back?: string; children: ReactNode }) {
  const { t } = useI18n();
  return (
    <div className="mt-24 flex flex-wrap items-center justify-between gap-12">
      {back ? <Link to={back} className="flex h-42 items-center gap-8 rounded-pill px-12 text-small font-medium hover:bg-surface"><Icon name="arrow-left" size={16} className="rtl:rotate-180" />{t("setup.back")}</Link> : <span />}
      <div className="flex items-center gap-12">{children}</div>
    </div>
  );
}

/** Saves one answer: field errors next to their fields, other errors above the buttons, then the next step. */
export function useSave() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { revalidate } = useRevalidator();
  const [busy, setBusy] = useState(false);
  const [fields, setFields] = useState<Record<string, string>>({});
  const [failed, setFailed] = useState<string | null>(null);
  const run = async (work: () => Promise<unknown>, then?: string) => {
    setBusy(true);
    setFields({});
    setFailed(null);
    try {
      await work();
      await revalidate();
      if (then) navigate(then);
      return true;
    } catch (error) {
      if (error instanceof ApiError && error.problem.fields) setFields(error.problem.fields);
      else if (error instanceof ApiError) setFailed(t(`setup.error.${error.code}`) === `setup.error.${error.code}` ? error.message : t(`setup.error.${error.code}`));
      else setFailed(t("state.offlineHint"));
      return false;
    } finally {
      setBusy(false);
    }
  };
  const fieldError = (name: string) => {
    const code = fields[name];
    if (!code) return null;
    const own = t(`setup.field.${code}`);
    return own === `setup.field.${code}` ? t(`field.${code}`) : own;
  };
  const failure = failed && <div className="mt-16"><Alert tone="bad" title={failed} /></div>;
  return { busy, run, fieldError, failure, touch: (name: string) => setFields(({ [name]: _, ...rest }) => rest) };
}

export const submit = (f: () => void) => (e: FormEvent) => { e.preventDefault(); f(); };
