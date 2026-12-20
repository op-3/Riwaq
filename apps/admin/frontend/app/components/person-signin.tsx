import { useState } from "react";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, Card, ChoiceCard, Dialog, MoreLink, SettingRow, Table } from "@riwaq/ui";
import { api, type PersonDetail, type PersonSignIn, type Session } from "../lib/api";
import { fullName } from "../lib/full-name";
import { useAction } from "../lib/use-action";
import { DeviceCell, EndSession, OnOff, useSignInNames } from "./signin-parts";

const SECOND = ["otp", "webauthn"];
const asksTwoStep = (s: PersonSignIn) => s.asked.some((a) => a === "CONFIGURE_TOTP" || a === "webauthn-register");

export function SignInSecurity({ signIn: s, onManage, inDirectory, personId, canChange }: { signIn: PersonSignIn; onManage?: () => void; inDirectory?: boolean; personId: string; canChange: boolean }) {
  const { t, format } = useI18n();
  const { busy, run } = useAction();
  const [ending, setEnding] = useState<string | null>(null);
  const second = s.methods.filter((m) => SECOND.includes(m.type));
  return (
    <Card title={t("signIn.security")} action={onManage && <MoreLink onClick={onManage}>{t("signIn.manage")}</MoreLink>}>
      <SettingRow title={t("signIn.twoStep")} hint={second.length ? [...new Set(second.map((m) => t(`signIn.method.${m.type}`)))].join(" · ") : t(asksTwoStep(s) ? "signIn.askedNext" : "signIn.notSetUp")}><OnOff on={second.length > 0} /></SettingRow>
      <SettingRow title={t("signIn.method.password")} hint={inDirectory ? t("providers.passwordThere") : s.passwordSetAt ? t("signIn.changedAt", { date: format.date(s.passwordSetAt) }) : t("signIn.noPassword")}>
        {!inDirectory && s.passwordSetAt && <Badge tone={s.asked.includes("UPDATE_PASSWORD") ? "warn" : "neutral"}>{t(s.asked.includes("UPDATE_PASSWORD") ? "signIn.mustChange" : "signIn.valid")}</Badge>}
      </SettingRow>
      {s.links.map((l) => (
        <SettingRow key={l.providerId} title={<>{t("idp.through")} <bdi>{l.provider}</bdi></>} hint={<>{t("idp.accountThere")} <bdi dir="ltr">{l.account}</bdi></>}>
          {canChange && (ending === l.providerId ? (
            <span className="flex gap-8">
              <Button kind="ghost" onClick={() => setEnding(null)}>{t("shell.cancel")}</Button>
              <Button kind="danger" loading={busy} onClick={() => void run(() => api.delete(`/people/${personId}/links/${l.providerId}`), t("idp.linkEnded")).then((ok) => { if (ok) setEnding(null); })}>{t("idp.endLinkNow")}</Button>
            </span>
          ) : <Button kind="secondary" onClick={() => setEnding(l.providerId)}>{t("idp.endLink")}</Button>)}
        </SettingRow>
      ))}
      {ending && <p className="mt-8 text-caption text-muted">{t("idp.endLinkHint")}</p>}
    </Card>
  );
}

export function LockedNotice({ person, signIn, canChange }: { person: PersonDetail; signIn: PersonSignIn; canChange: boolean }) {
  const { t } = useI18n();
  const { busy, run } = useAction();
  if (!signIn.locked) return null;
  return (
    <Alert tone="bad" title={t("signIn.isLocked", { name: fullName(person) })} action={canChange && <Button kind="secondary" loading={busy} onClick={() => void run(() => api.post(`/people/${person.id}/unlock`, {}), t("signIn.unlocked"))}>{t("signIn.unlock")}</Button>}>
      {t("signIn.lockedTries", { count: signIn.failures })}
    </Alert>
  );
}

export function ResetPassword({ person, onClose }: { person: PersonDetail; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const [how, setHow] = useState<"email" | "next_sign_in">("email");
  const submit = async () => { if (await run(() => api.post(`/people/${person.id}/password-reset`, { how }), t(how === "email" ? "signIn.linkSent" : "signIn.willChange"))) onClose(); };
  return (
    <Dialog title={t("signIn.resetTitle", { name: fullName(person) })} description={t("signIn.resetHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t(how === "email" ? "signIn.sendLink" : "signIn.require")}</Button></>}>
      {failure}
      <ChoiceCard name="how" icon="mail" checked={how === "email"} onChange={() => setHow("email")} title={t("signIn.emailLink")} hint={t("signIn.emailLinkHint")} />
      <ChoiceCard name="how" icon="log-in" checked={how === "next_sign_in"} onChange={() => setHow("next_sign_in")} title={t("signIn.atNext")} hint={t("signIn.atNextHint")} />
    </Dialog>
  );
}

export function ManageTwoStep({ person, signIn: s, onClose }: { person: PersonDetail; signIn: PersonSignIn; onClose: () => void }) {
  const { t, format } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const [removing, setRemoving] = useState<string | null>(null);
  const base = `/people/${person.id}/two-step`;
  const shown = (["otp", "webauthn", "webauthn-passwordless", "recovery-authn-codes"] as const).flatMap((type): { type: string; m: PersonSignIn["methods"][number] | null }[] => {
    const have = s.methods.filter((m) => m.type === type);
    return have.length ? have.map((m) => ({ type, m })) : type === "webauthn-passwordless" ? [] : [{ type, m: null }]; // Passkeys only when there is one.
  });
  return (
    <Dialog width={520} title={t("signIn.twoStepOf", { name: fullName(person) })} description={t("signIn.twoStepHint")} onClose={onClose}
      footer={<>
        <Button kind="secondary" loading={busy && !removing} onClick={() => void run(() => api.post(base, { method: "otp" }), t("signIn.willAsk"))}>{t("signIn.askAgain")}</Button>
        <Button onClick={onClose}>{t("signIn.done")}</Button>
      </>}>
      {failure}
      <div>
        {shown.map(({ type, m }) => (
          <SettingRow key={m?.id ?? type} title={m?.label && type !== "recovery-authn-codes" ? <>{t(`signIn.method.${type}`)} · <bdi>{m.label}</bdi></> : t(`signIn.method.${type}`)}
            hint={!m ? t("signIn.notSetUp") : m.left !== null && m.total !== null ? t("signIn.codesLeft", { left: m.left, total: m.total }) : t("signIn.addedAt", { date: format.date(m.createdAt) })}>
            {!m ? <OnOff on={false} /> : removing === m.id ? (
              <span className="flex gap-8">
                <Button kind="ghost" onClick={() => setRemoving(null)}>{t("shell.cancel")}</Button>
                <Button kind="danger" loading={busy} onClick={() => void run(() => api.delete(`${base}/${m.id}`), t("signIn.removed")).then((ok) => { if (ok) setRemoving(null); })}>{t("signIn.removeNow")}</Button>
              </span>
            ) : <Button kind="secondary" onClick={() => setRemoving(m.id)}>{t("signIn.remove")}</Button>}
          </SettingRow>
        ))}
      </div>
      {removing && <Alert tone="warn" title={t("signIn.removeWarn")} />}
      {asksTwoStep(s) && <Alert title={t("signIn.askedNext")} />}
    </Dialog>
  );
}

export function PersonSessions({ person, sessions, canChange }: { person: PersonDetail; sessions: Page<Session>; canChange: boolean }) {
  const { t, format } = useI18n();
  const names = useSignInNames();
  const { busy, run } = useAction();
  const [ending, setEnding] = useState<Session | null>(null);
  return (
    <Card title={t("signIn.openSessions")} action={canChange && sessions.items.length > 0 && <Button kind="secondary" icon="log-out" loading={busy} onClick={() => void run(() => api.delete(`/people/${person.id}/sessions`), t("signIn.endedPerson"))}>{t("signIn.endEvery")}</Button>}>
      <Table flat label={t("signIn.openSessions")} rows={sessions.items} rowKey={(s) => s.id} empty={<p className="text-small text-muted">{t("signIn.notSignedIn")}</p>} columns={[
        { key: "device", header: t("signIn.device"), cell: (s) => <DeviceCell session={s} /> },
        { key: "app", header: t("signIn.app"), secondary: true, cell: (s) => s.apps.map(names.app).join(" · ") },
        { key: "started", header: t("signIn.started"), secondary: true, cell: (s) => <span className="text-muted">{format.when(s.startedAt)}</span> },
        { key: "seen", header: t("signIn.lastSeen"), secondary: true, cell: (s) => <span className="text-muted">{format.when(s.lastSeenAt)}</span> },
        { key: "end", header: <span className="sr-only">{t("signIn.end")}</span>, className: "text-end", cell: (s) => (s.current ? <span className="text-muted">{t("signIn.thisOne")}</span> : canChange && <Button kind="ghost" onClick={() => setEnding(s)}>{t("signIn.endShort")}</Button>) },
      ]} />
      {ending && <EndSession session={ending} onClose={() => setEnding(null)} />}
    </Card>
  );
}
