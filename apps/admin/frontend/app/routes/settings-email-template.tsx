import { useRef, useState } from "react";
import { useSearchParams } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Button, Card, Field, PageTitle, Segmented, TextArea, TextInput } from "@riwaq/ui";
import { Header } from "../components/header";
import { api, type MailTemplate, type MailTemplates, type Organization } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/settings-email-template";

type Lang = "en" | "ar";
// The lines Riwaq adds under every message. They are not part of what can be edited.
const FIXED = {
  en: { brand: "Riwaq", works: "The link works once, for 7 days.", ignore: "Didn’t expect this? Ignore this email and nothing changes." },
  ar: { brand: "رِواق", works: "يعمل الرابط مرة واحدة، لمدة 7 أيام.", ignore: "لم تتوقع هذه الرسالة؟ تجاهلها ولن يتغير شيء." },
};

export async function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  const [all, organization] = await Promise.all([
    api.get<MailTemplates>("/settings/mail/templates", undefined, request.signal),
    api.get<Organization>("/organization", undefined, request.signal).catch(() => null),
  ]);
  const template = all.templates.find((x) => x.id === params.id);
  if (!template) throw new Response(null, { status: 404 });
  return { template, organization };
}

export default function TemplateEditor({ loaderData: { template, organization } }: Route.ComponentProps) {
  const [params, setParams] = useSearchParams();
  const lang: Lang = params.get("lang") === "en" ? "en" : "ar";
  // A fresh form per language and per saved state, so nothing typed for one language lands in the other.
  return <Editor key={`${lang}:${JSON.stringify(template.langs[lang])}`} id={template.id} lang={lang} saved={template.langs[lang]} organization={organization}
    onLang={(v) => setParams(v === "ar" ? {} : { lang: v }, { replace: true })} />;
}

function Editor({ id, lang, saved, organization, onLang }: { id: MailTemplate["id"]; lang: Lang; saved: MailTemplate["langs"][Lang]; organization: Organization | null; onLang: (v: Lang) => void }) {
  const { t } = useI18n();
  const change = useCan()("settings", "change");
  const { busy, run, fieldError, touch } = useAction();
  const [form, setForm] = useState({ subject: saved.subject, title: saved.title, text: saved.text, button: saved.button });
  const text = useRef<HTMLTextAreaElement>(null);
  const dirty = (Object.keys(form) as (keyof typeof form)[]).some((k) => form[k] !== saved[k]);
  const set = (key: keyof typeof form) => (e: { target: { value: string } }) => { touch(key); setForm({ ...form, [key]: e.target.value }); };
  const name = (lang === "ar" ? organization?.nameAr : organization?.nameEn) || FIXED[lang].brand;
  const filled = (s: string) => s.replaceAll("{organization}", name);
  const insert = () => {
    const el = text.current!, at = el.selectionStart ?? form.text.length;
    setForm({ ...form, text: `${form.text.slice(0, at)}{organization}${form.text.slice(el.selectionEnd ?? at)}` });
    touch("text");
    el.focus();
  };
  const path = `/settings/mail/templates/${id}/${lang}`;
  return (
    <>
      <title>{`${t(`templates.names.${id}`)} · Riwaq Admin`}</title>
      <Header><PageTitle title={t(`templates.names.${id}`)} parent={{ to: "/settings/email", label: t("settings.email") }} /></Header>
      <div className="mb-16 flex flex-wrap items-center justify-between gap-12">
        <Segmented label={t("templates.language")} value={lang} onChange={onLang} options={[{ value: "ar", label: t("templates.ar") }, { value: "en", label: t("templates.en") }]} />
        {change && (
          <div className="flex gap-8">
            <Button kind="ghost" disabled={busy || !saved.custom} onClick={() => void run(() => api.delete(path), t("templates.restored"))}>{t("templates.restore")}</Button>
            <Button loading={busy} disabled={!dirty} onClick={() => void run(() => api.put(path, form), t("notices.saved"))}>{t("notices.save")}</Button>
          </div>
        )}
      </div>
      <div className="grid items-start gap-16 lg:grid-cols-2">
        <Card>
          <div className="flex flex-col gap-18" dir={lang === "ar" ? "rtl" : "ltr"}>
            <Field label={t("templates.subject")} error={fieldError("subject")}><TextInput required maxLength={150} disabled={!change} value={form.subject} onChange={set("subject")} /></Field>
            <Field label={t("templates.heading")} error={fieldError("title")}><TextInput required maxLength={100} disabled={!change} value={form.title} onChange={set("title")} /></Field>
            <Field label={t("templates.message")} error={fieldError("text")}><TextArea ref={text} required rows={6} maxLength={1000} disabled={!change} value={form.text} onChange={set("text")} /></Field>
            <Field label={t("templates.button")} error={fieldError("button")}><TextInput required maxLength={40} disabled={!change} value={form.button} onChange={set("button")} /></Field>
          </div>
          {change && (
            <div className="mt-18">
              <p className="mb-8 text-small text-muted">{t("templates.insert")}</p>
              <button type="button" onClick={insert} className="rounded-pill bg-lav-soft px-12 py-6 text-small text-violet hover:bg-lav"><bdi dir="ltr">{"{organization}"}</bdi></button>
              <p className="mt-12 text-small text-muted">{t("templates.insertHint")}</p>
            </div>
          )}
        </Card>
        <section aria-label={t("templates.preview")}>
          <p className="mb-8 text-small text-muted">{t("templates.preview")}: <bdi>{filled(form.subject)}</bdi></p>
          <div lang={lang} dir={lang === "ar" ? "rtl" : "ltr"} className="rounded-xl bg-surface p-28">
            <p className="mb-20 text-card">{FIXED[lang].brand}{organization && <span className="text-muted"> · <bdi>{name}</bdi></span>}</p>
            <p className="mb-8 text-section">{filled(form.title)}</p>
            <p className="mb-20 whitespace-pre-line text-body">{filled(form.text)}</p>
            <p className="mb-20"><span className="inline-block rounded-pill bg-ink px-24 py-10 text-small font-medium text-white">{form.button}</span></p>
            <p className="text-small text-muted">{FIXED[lang].works}</p>
            <p className="text-small text-muted">{FIXED[lang].ignore}</p>
          </div>
          <p className="mt-12 text-small text-muted">{t("templates.previewHint")}</p>
        </section>
      </div>
    </>
  );
}
