import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Card, Field, PageTitle, Select, SettingRow, Switch, TextInput } from "@riwaq/ui";
import { Header } from "../components/header";
import { ReadOnlyNote, SignInTabs, useSignInNames } from "../components/signin-parts";
import { api, type SignInSettings } from "../lib/api";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/signin-policies";

export const clientLoader = ({ request }: Route.ClientLoaderArgs) => api.get<SignInSettings>("/sign-in/settings", undefined, request.signal);

type Form = Pick<SignInSettings, "password" | "sessions" | "lockout" | "resetByEmail">;
const pick = ({ password, sessions, lockout, resetByEmail }: Form): Form => ({ password, sessions, lockout, resetByEmail });

export default function Policies({ loaderData: saved }: Route.ComponentProps) {
  const { t } = useI18n();
  const names = useSignInNames();
  const editable = useMe().permissions.signin?.change === "all";
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [form, setForm] = useState<Form>(pick(saved));
  const [length, setLength] = useState(String(saved.password.minLength));
  const now: Form = { ...form, password: { ...form.password, minLength: Number(length) || 0 } };
  const same = (a: Form, b: Form) => JSON.stringify(pick(a)) === JSON.stringify(pick(b));
  const set = <K extends "password" | "sessions" | "lockout">(group: K, key: keyof Form[K] & string, value: number | boolean) => { touch(`${group}.${key}`); setForm({ ...form, [group]: { ...form[group], [key]: value } }); };
  const save = () => run(() => api.put("/sign-in/settings", { ...now, methods: saved.methods, twoStepFor: saved.twoStepFor }), t("people.saved"));
  const choose = (group: "password" | "sessions" | "lockout", key: string, label: string, usual: number[], text: (n: number) => string) => {
    const value = (form[group] as Record<string, number>)[key]!;
    return <Field label={label} error={fieldError(`${group}.${key}`)}><Select disabled={!editable} value={String(value)} onChange={(e) => set(group, key as never, Number(e.target.value))} options={names.choices(usual, value, text)} /></Field>;
  };

  return (
    <>
      <title>{`${t("signIn.policies")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("signIn.title")} /></Header>
      <SignInTabs actions={editable && (
        <>
          <Button kind="ghost" disabled={same(now, saved.defaults)} onClick={() => { setForm(pick(saved.defaults)); setLength(String(saved.defaults.password.minLength)); }}>{t("signIn.defaults")}</Button>
          <Button loading={busy} disabled={same(now, saved)} onClick={() => void save()}>{t("shell.save")}</Button>
        </>
      )} />
      {!editable && <ReadOnlyNote />}
      {failure && <div className="mb-16">{failure}</div>}
      <div className="grid items-start gap-16 lg:grid-cols-2">
        <Card title={t("signIn.passwords")}>
          <div className="mb-18 grid gap-16 md:grid-cols-2">
            <Field label={t("signIn.minLength")} hint={t("signIn.minLengthHint")} error={fieldError("password.minLength")}><TextInput ltr inputMode="numeric" disabled={!editable} value={length} onChange={(e) => { touch("password.minLength"); setLength(e.target.value); }} /></Field>
            {choose("password", "maxAgeDays", t("signIn.changeEvery"), [90, 180, 365, 0], (n) => (n === 0 ? t("signIn.never") : t("signIn.days", { count: n })))}
          </div>
          <SettingRow title={t("signIn.blockCommon")} hint={t("signIn.blockCommonHint")}><Switch label={t("signIn.blockCommon")} disabled={!editable} checked={form.password.blockCommon} onChange={(v) => set("password", "blockCommon", v)} /></SettingRow>
          <SettingRow title={t("signIn.remember", { count: form.password.history || 5 })} hint={t("signIn.rememberHint")}><Switch label={t("signIn.remember", { count: form.password.history || 5 })} disabled={!editable} checked={form.password.history > 0} onChange={(v) => set("password", "history", v ? saved.password.history || 5 : 0)} /></SettingRow>
        </Card>
        <Card title={t("signIn.sessions")}>
          <div className="grid gap-16 md:grid-cols-2">
            {choose("sessions", "maxMinutes", t("signIn.maxSession"), [240, 480, 720, 1440, 10080], names.duration)}
            {choose("sessions", "idleMinutes", t("signIn.idle"), [15, 30, 60, 240, 480], names.duration)}
          </div>
          <p className="mt-14 text-small text-muted">{t("signIn.sessionHint")}</p>
        </Card>
        <Card title={t("signIn.restrictions")}>
          <div className="grid gap-16 md:grid-cols-2">
            {choose("lockout", "attempts", t("signIn.lockAfter"), [3, 5, 10, 20], (n) => t("signIn.failedTries", { count: n }))}
            {choose("lockout", "minutes", t("signIn.unlockAfter"), [5, 15, 30, 60, 1440], names.duration)}
          </div>
          <p className="mt-14 text-small text-muted">{t("signIn.lockHint")}</p>
        </Card>
        <Card title={t("signIn.recovery")}>
          <SettingRow title={t("signIn.byEmail")} hint={t("signIn.byEmailHint")}><Switch label={t("signIn.byEmail")} disabled={!editable} checked={form.resetByEmail} onChange={(v) => setForm({ ...form, resetByEmail: v })} /></SettingRow>
        </Card>
      </div>
    </>
  );
}
