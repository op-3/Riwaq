import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Field, Select, TextInput } from "@riwaq/ui";
import { Panel, StepActions, StepTitle, submit, useSave } from "../components/setup-parts";
import { next, previous, setupApi } from "../lib/setup";
import { useSetupState } from "./setup-shell";

const zoneLabel = (zone: string) => `${zone.replaceAll("_", " ")} (${new Intl.DateTimeFormat("en", { timeZone: zone, timeZoneName: "shortOffset" }).formatToParts().find((p) => p.type === "timeZoneName")?.value.replace("GMT", "UTC") ?? ""})`;

export default function Organization() {
  const { t, lang: uiLang } = useI18n();
  const { answers } = useSetupState();
  const here = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const [form, setForm] = useState({ nameEn: "", nameAr: "", timeZone: here || "UTC", ...answers.organization });
  const [lang, setLang] = useState(answers.lang || uiLang);
  const { busy, run, fieldError, failure, touch } = useSave();
  const zones = [...new Set([form.timeZone, "UTC", ...Intl.supportedValuesOf("timeZone")])];
  const change = (part: Partial<typeof form>) => { setForm({ ...form, ...part }); Object.keys(part).forEach(touch); };
  const save = () => run(async () => { await setupApi.put("/answers/organization", form); await setupApi.put("/answers/lang", { lang }); }, next("organization"));
  return (
    <form onSubmit={submit(save)}>
      <StepTitle title={t("setup.org.title")} sub={t("setup.org.sub")} />
      <Panel className="flex flex-col gap-20">
        <Field label={t("setup.org.nameEn")} error={fieldError("nameEn")}><TextInput dir="ltr" required value={form.nameEn} onChange={(e) => change({ nameEn: e.target.value })} /></Field>
        <Field label={t("setup.org.nameAr")} error={fieldError("nameAr")}><TextInput dir="rtl" required value={form.nameAr} onChange={(e) => change({ nameAr: e.target.value })} /></Field>
        <div className="grid gap-20 md:grid-cols-2">
          <Field label={t("setup.org.lang")} error={fieldError("lang")}>
            <Select value={lang} onChange={(e) => setLang(e.target.value as "en" | "ar")} options={[{ value: "ar", label: t("org.langs.ar") }, { value: "en", label: t("org.langs.en") }]} />
          </Field>
          <Field label={t("setup.org.timeZone")} error={fieldError("timeZone")}>
            <Select value={form.timeZone} onChange={(e) => change({ timeZone: e.target.value })} options={zones.map((z) => ({ value: z, label: zoneLabel(z) }))} />
          </Field>
        </div>
      </Panel>
      {failure}
      <StepActions back={previous("organization")}><Button type="submit" loading={busy}>{t("setup.continue")}</Button></StepActions>
    </form>
  );
}
