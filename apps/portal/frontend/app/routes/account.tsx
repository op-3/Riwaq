import { useEffect } from "react";
import { useLocation } from "react-router";
import { useI18n, type Lang } from "@riwaq/i18n";
import { Avatar, Button, Field, Segmented, SettingRow, TextInput } from "@riwaq/ui";
import { signIn } from "../lib/api";
import { useMe } from "./layout";

/**
 * The person's own account. Name and email belong to Admin's directory and are shown, not changed, here. The
 * password and the second step are changed on the sign-in service's own pages, which return here.
 */
export default function Account() {
  const { t, lang, setLang } = useI18n();
  const me = useMe();
  const { hash } = useLocation();
  useEffect(() => { if (hash === "#security") document.getElementById("security")?.scrollIntoView({ block: "start" }); }, [hash]);
  return (
    <div className="mx-auto mt-24 grid w-full max-w-1000 gap-16 md:mt-[100px] md:grid-cols-[280px_1fr]">
      <section className="flex flex-col items-center self-start rounded-2xl bg-surface px-20 py-28 text-center">
        <Avatar name={me.name} size={104} />
        <h1 className="mt-16 text-section"><bdi>{me.name}</bdi></h1>
        {me.jobTitle && <p className="mt-4 text-body text-muted"><bdi>{me.jobTitle}</bdi></p>}
      </section>
      <section aria-labelledby="account-title" className="rounded-2xl bg-surface p-20 md:p-28">
        <h2 id="account-title" className="text-section">{t("account.title")}</h2>
        <div className="mt-20 grid gap-16 md:grid-cols-2">
          <Field label={t("account.name")}><TextInput value={me.name} readOnly className="bg-canvas! text-muted" /></Field>
          <Field label={t("account.email")}><TextInput value={me.email} readOnly ltr className="bg-canvas! text-muted" /></Field>
        </div>
        <p className="mt-8 text-caption text-muted">{t("account.managed")}</p>
        <div className="mt-20 border-t border-line pt-16">
          <SettingRow title={t("account.language")}>
            <Segmented<Lang> label={t("account.language")} value={lang} onChange={setLang}
              options={[{ value: "ar", label: t("langName.ar") }, { value: "en", label: t("langName.en") }]} />
          </SettingRow>
        </div>
        <div id="security" className="mt-16 scroll-mt-24 border-t border-line pt-16">
          <h3 className="mb-12 text-card">{t("account.security")}</h3>
          {me.directory
            ? <SettingRow title={t("account.password")} hint={t("account.passwordDirectory")} />
            : <SettingRow title={t("account.password")} hint={t("account.passwordHint")}><Button kind="secondary" onClick={() => signIn("password")}>{t("account.change")}</Button></SettingRow>}
          <SettingRow title={t("account.twoStep")} hint={t("account.twoStepHint")}><Button kind="secondary" onClick={() => signIn("two_step")}>{t("account.add")}</Button></SettingRow>
        </div>
      </section>
    </div>
  );
}
