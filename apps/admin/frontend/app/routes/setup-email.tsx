import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Field, Icon, PasswordInput, Select, TextInput } from "@riwaq/ui";
import { Panel, StepActions, StepTitle, submit, useSave } from "../components/setup-parts";
import { next, previous, setupApi } from "../lib/setup";
import { useSetupState } from "./setup-shell";

export default function EmailStep() {
  const { t } = useI18n();
  const { answers, hasMailPassword } = useSetupState();
  const before = answers.email && !answers.email.skip ? answers.email : undefined;
  const [form, setForm] = useState({ host: "", port: 587, security: "starttls" as "starttls" | "tls" | "none", username: "", fromAddress: "", fromName: "Riwaq", ...before });
  const [password, setPassword] = useState("");
  const [sent, setSent] = useState<string | null>(null);
  const save = useSave();
  const test = useSave();
  const change = (part: Partial<typeof form>) => { setForm({ ...form, ...part }); setSent(null); Object.keys(part).forEach(save.touch); };
  const body = { ...form, port: Number(form.port), skip: false, ...(password ? { password } : {}) };
  const err = (n: string) => save.fieldError(n) ?? test.fieldError(n);
  return (
    <form onSubmit={submit(() => save.run(() => setupApi.put("/answers/email", body), next("email")))}>
      <StepTitle title={t("setup.mail.title")} sub={t("setup.mail.sub")} />
      <Panel className="flex flex-col gap-20">
        <div className="grid gap-20 md:grid-cols-[1fr_160px]">
          <Field label={t("setup.mail.host")} error={err("host")}><TextInput ltr required placeholder="smtp.example.om" value={form.host} onChange={(e) => change({ host: e.target.value })} /></Field>
          <Field label={t("setup.mail.port")} error={err("port")}><TextInput ltr required inputMode="numeric" value={String(form.port)} onChange={(e) => change({ port: Number(e.target.value.replace(/\D/g, "")) })} /></Field>
        </div>
        <Field label={t("setup.mail.security")} error={err("security")}>
          <Select value={form.security} onChange={(e) => change({ security: e.target.value as typeof form.security })}
            options={[{ value: "starttls", label: "STARTTLS" }, { value: "tls", label: "TLS" }, { value: "none", label: t("setup.mail.none") }]} />
        </Field>
        <div className="grid gap-20 md:grid-cols-2">
          <Field label={t("setup.mail.username")} error={err("username")} hint={t("setup.mail.usernameHint")}><TextInput ltr autoComplete="off" value={form.username} onChange={(e) => change({ username: e.target.value })} /></Field>
          <Field label={t("setup.mail.password")} error={err("password")} hint={hasMailPassword && !password ? t("setup.mail.kept") : undefined}>
            <PasswordInput autoComplete="new-password" value={password} onChange={(e) => { setPassword(e.target.value); setSent(null); save.touch("password"); }} />
          </Field>
        </div>
        <div className="grid gap-20 md:grid-cols-2">
          <Field label={t("setup.mail.from")} error={err("fromAddress")}><TextInput ltr type="email" required value={form.fromAddress} onChange={(e) => change({ fromAddress: e.target.value })} /></Field>
          <Field label={t("setup.mail.fromName")} error={err("fromName")}><TextInput value={form.fromName} onChange={(e) => change({ fromName: e.target.value })} /></Field>
        </div>
        <div className="flex flex-wrap items-center gap-12">
          <Button kind="secondary" icon="send" loading={test.busy}
            onClick={() => test.run(async () => { await setupApi.post("/check/email", body); setSent(answers.administrator?.email ?? ""); })}>{t("setup.mail.test")}</Button>
          {sent !== null && <span className="flex items-center gap-8 text-small text-ok"><Icon name="circle-check" size={18} />{t("setup.mail.sent", { to: sent })}</span>}
        </div>
        {test.failure}
      </Panel>
      {save.failure}
      <StepActions back={previous("email")}>
        <Button kind="ghost" onClick={() => save.run(() => setupApi.put("/answers/email", { skip: true }), next("email"))}>{t("setup.skip")}</Button>
        <Button type="submit" loading={save.busy}>{t("setup.continue")}</Button>
      </StepActions>
    </form>
  );
}
