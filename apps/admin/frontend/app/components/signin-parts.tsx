import { useEffect, type ReactNode } from "react";
import { useRevalidator } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Avatar, Badge, Button, Dialog, IconTile, Tabs, TwoLine, type IconName } from "@riwaq/ui";
import { api, type Device, type Directory, type Provider, type Session } from "../lib/api";
import { fullName } from "../lib/full-name";
import { useAction } from "../lib/use-action";

export function SignInTabs({ actions }: { actions?: ReactNode }) {
  const { t } = useI18n();
  return <Tabs label={t("signIn.title")} actions={actions} items={[
    { to: "/sign-in", label: t("signIn.overview"), end: true }, { to: "/sign-in/methods", label: t("signIn.methods") }, { to: "/sign-in/policies", label: t("signIn.policies") }, { to: "/sign-in/providers", label: t("providers.title") }, { to: "/sign-in/apps", label: t("capp.title") },
    { to: "/sign-in/sessions", label: t("signIn.sessions") }, { to: "/sign-in/history", label: t("signIn.history") },
  ]} />;
}

const KIND: Record<Device["kind"], IconName> = { desktop: "monitor", tablet: "app-window", phone: "smartphone" };

export function useSignInNames() {
  const { t } = useI18n();
  const duration = (minutes: number) => (minutes % 1440 === 0 ? t("signIn.days", { count: minutes / 1440 }) : minutes % 60 === 0 ? t("signIn.hours", { count: minutes / 60 }) : t("signIn.minutes", { count: minutes }));
  return {
    app: (id: string) => { const key = `apps.${id}`, text = t(key); return text === key ? id : text; },
    device: (d: Device | null) => (d ? [d.browser, d.system].filter(Boolean).join(" · ") : t("signIn.unknownDevice")),
    duration,
    /** A value that was set elsewhere stays visible, even when it is not one of the usual ones. */
    choices: (usual: number[], now: number, label: (n: number) => string) => [...new Set([...usual, now])].sort((a, b) => (a === 0 ? 1 : b === 0 ? -1 : a - b)).map((n) => ({ value: String(n), label: label(n) })),
  };
}

export function DeviceCell({ session }: { session: { device: Device | null; ip: string } }) {
  const names = useSignInNames();
  return <TwoLine lead={<IconTile icon={session.device ? KIND[session.device.kind] : "circle-help"} size={34} />} title={names.device(session.device)} sub={session.ip} />;
}

export function PersonCell({ person, sub }: { person: { firstName: string; lastName: string; email: string }; sub?: string }) {
  const name = fullName(person);
  return <TwoLine lead={<Avatar name={name} size={34} />} title={name} sub={sub} />;
}

export function EndSession({ session, onClose }: { session: Session; onClose: () => void }) {
  const { t } = useI18n();
  const names = useSignInNames();
  const { busy, run, failure } = useAction("inline");
  const submit = async () => { if (await run(() => api.delete(`/sessions/${session.id}`), t("signIn.ended"))) onClose(); };
  return (
    <Dialog icon="log-out" tone="warn" title={t("signIn.endTitle", { name: fullName(session.person) })} description={t("signIn.endHint", { device: names.device(session.device) })} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("signIn.end")}</Button></>}>
      {failure}
    </Dialog>
  );
}

export const METHOD_ICON = { otp: "smartphone", webauthn: "key-round", "webauthn-passwordless": "fingerprint", "recovery-authn-codes": "file-text" } as const satisfies Record<string, IconName>;

export function OnOff({ on }: { on: boolean }) {
  const { t } = useI18n();
  return <Badge tone={on ? "ok" : "neutral"}>{t(on ? "audit.on" : "audit.off")}</Badge>;
}

export function DirectoryStatus({ directory: d }: { directory: Directory }) {
  const { t } = useI18n();
  const state = !d.enabled ? "off" : d.lastError ? "failed" : d.syncedAt ? "ok" : "waiting";
  return <Badge tone={({ off: "neutral", failed: "bad", ok: "ok", waiting: "info" } as const)[state]}>{t(`providers.status.${state}`)}</Badge>;
}

export function ProviderStatus({ provider: p }: { provider: Provider }) {
  const { t } = useI18n();
  return <Badge tone={({ off: "neutral", failing: "bad", working: "ok", unused: "info" } as const)[p.status]}>{t(`idp.status.${p.status}`)}</Badge>;
}

/** Reloads the page data every two seconds while something is still running on the server. */
export function useKeepFresh(on: boolean) {
  const { revalidate } = useRevalidator();
  useEffect(() => {
    if (!on) return;
    const timer = setInterval(() => { void revalidate(); }, 2000);
    return () => clearInterval(timer);
  }, [on, revalidate]);
}

export function ReadOnlyNote() {
  const { t } = useI18n();
  return <div className="mb-16"><Alert title={t("signIn.readOnly")} /></div>;
}
