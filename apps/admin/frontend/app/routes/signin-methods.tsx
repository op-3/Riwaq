import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, IconTile, PageTitle, Segmented, SettingRow, Switch, type IconName } from "@riwaq/ui";
import { Header } from "../components/header";
import { ReadOnlyNote, SignInTabs } from "../components/signin-parts";
import { api, type SignInSettings } from "../lib/api";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/signin-methods";

export const clientLoader = ({ request }: Route.ClientLoaderArgs) => api.get<SignInSettings>("/sign-in/settings", undefined, request.signal);

type Key = keyof SignInSettings["methods"];
const NAME = { otp: "otp", securityKey: "webauthn", recoveryCodes: "recovery-authn-codes", passkey: "webauthn-passwordless" } as const;

export default function Methods({ loaderData: saved }: Route.ComponentProps) {
  const { t } = useI18n();
  const editable = useMe().permissions.signin?.change === "all";
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [methods, setMethods] = useState(saved.methods);
  const [who, setWho] = useState(saved.twoStepFor);
  const dirty = who !== saved.twoStepFor || (Object.keys(methods) as Key[]).some((k) => methods[k] !== saved.methods[k]);
  const save = () => run(() => api.put("/sign-in/settings", { methods, twoStepFor: who, password: saved.password, sessions: saved.sessions, lockout: saved.lockout, resetByEmail: saved.resetByEmail }), t("people.saved"));

  const card = (icon: IconName, name: string, about: string, people: number | null, control: React.ReactNode, on = true) => (
    <section key={name} className="rounded-lg bg-surface p-20">
      <div className="flex items-start justify-between"><IconTile icon={icon} tone={on ? "strong" : "neutral"} size={40} />{control}</div>
      <h3 className="mt-14 text-card">{name}</h3>
      <p className="mt-6 text-small text-muted">{about}</p>
      <p className="mt-8 text-caption text-violet">{!on ? t("audit.off") : people === null ? t("signIn.always") : t("groups.people", { count: people })}</p>
    </section>
  );
  const choice = (key: Key, icon: IconName) => card(icon, t(`signIn.method.${NAME[key]}`), t(`signIn.methodHint.${NAME[key]}`), saved.coverage[key],
    <Switch label={t(`signIn.method.${NAME[key]}`)} checked={methods[key]} disabled={!editable} onChange={(on) => { touch("twoStepFor"); setMethods({ ...methods, [key]: on }); }} />, methods[key]);

  return (
    <>
      <title>{`${t("signIn.methods")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("signIn.title")} /></Header>
      <SignInTabs actions={editable && <Button loading={busy} disabled={!dirty} onClick={() => void save()}>{t("shell.save")}</Button>} />
      {!editable && <ReadOnlyNote />}
      {failure && <div className="mb-16">{failure}</div>}
      <h2 className="mb-12 text-card">{t("signIn.firstStep")}</h2>
      <div className="grid gap-16 md:grid-cols-2 lg:grid-cols-3">
        {card("lock", t("signIn.method.password"), t("signIn.methodHint.password"), null, null)}
        {choice("passkey", "fingerprint")}
      </div>
      <h2 className="mt-24 mb-12 text-card">{t("signIn.secondStep")}</h2>
      <div className="grid gap-16 md:grid-cols-2 lg:grid-cols-3">{choice("otp", "smartphone")}{choice("securityKey", "key-round")}{choice("recoveryCodes", "file-text")}</div>
      <section className="mt-16 rounded-lg bg-surface p-20">
        <SettingRow title={t("signIn.who")} hint={fieldError("twoStepFor") ? <span role="alert" className="text-bad">{fieldError("twoStepFor")}</span> : t(`signIn.whoHint.${who}`)}>
          <fieldset disabled={!editable}><Segmented label={t("signIn.who")} value={who} onChange={(v) => { touch("twoStepFor"); setWho(v); }} options={(["administrators", "everyone", "no_one"] as const).map((v) => ({ value: v, label: t(`signIn.whoOptions.${v}`) }))} /></fieldset>
        </SettingRow>
      </section>
    </>
  );
}
