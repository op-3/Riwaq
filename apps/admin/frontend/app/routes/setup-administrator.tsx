import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Field, PasswordInput, TextInput } from "@riwaq/ui";
import { Panel, StepActions, StepTitle, submit, useSave } from "../components/setup-parts";
import { next, previous, setupApi } from "../lib/setup";
import { useSetupState } from "./setup-shell";

export default function Administrator() {
  const { t, format } = useI18n();
  const { answers, hasPassword } = useSetupState();
  const [form, setForm] = useState({ firstName: "", lastName: "", email: "", ...answers.administrator });
  const [password, setPassword] = useState("");
  const { busy, run, fieldError, failure, touch } = useSave();
  const min = answers.security?.level === "government" ? 12 : 10;
  const length = [...password].length;
  const change = (part: Partial<typeof form>) => { setForm({ ...form, ...part }); Object.keys(part).forEach(touch); };
  // An empty password keeps the one already chosen.
  const save = () => run(() => setupApi.put("/answers/administrator", { ...form, ...(password ? { password } : {}) }), next("administrator"));
  const hint = password
    ? length >= min ? t("setup.admin.long", { n: format.number(length) }) : t("setup.admin.short", { n: format.number(min) })
    : hasPassword ? t("setup.admin.kept") : t("setup.admin.rule", { n: format.number(min) });
  return (
    <form onSubmit={submit(save)}>
      <StepTitle title={t("setup.admin.title")} sub={t("setup.admin.sub")} />
      <Panel className="flex flex-col gap-20">
        <div className="grid gap-20 md:grid-cols-2">
          <Field label={t("setup.admin.firstName")} error={fieldError("firstName")}><TextInput required autoComplete="given-name" value={form.firstName} onChange={(e) => change({ firstName: e.target.value })} /></Field>
          <Field label={t("setup.admin.lastName")} error={fieldError("lastName")}><TextInput required autoComplete="family-name" value={form.lastName} onChange={(e) => change({ lastName: e.target.value })} /></Field>
        </div>
        <Field label={t("setup.admin.email")} error={fieldError("email")}><TextInput ltr type="email" required autoComplete="email" value={form.email} onChange={(e) => change({ email: e.target.value })} /></Field>
        <Field label={t("setup.admin.password")} error={fieldError("password")} hint={hint} ok={password ? length >= min : undefined}>
          <PasswordInput autoComplete="new-password" required={!hasPassword} value={password} onChange={(e) => { setPassword(e.target.value); touch("password"); }} />
        </Field>
        <p className="text-caption text-muted">{t("setup.admin.list")}</p>
      </Panel>
      {failure}
      <StepActions back={previous("administrator")}><Button type="submit" loading={busy}>{t("setup.continue")}</Button></StepActions>
    </form>
  );
}
