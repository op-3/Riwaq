import { useEffect, useRef, useState } from "react";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Button, Dialog, Field, Icon, Select } from "@riwaq/ui";
import { api, type Department, type GroupRow, type PersonRow } from "../lib/api";
import { isEmail, readEmails } from "../lib/emails";
import { fullName } from "../lib/full-name";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import { departmentOptions, useNames } from "./people-parts";

const MAX = 200;

function Days({ value, onChange }: { value: string; onChange: (days: string) => void }) {
  const { t } = useI18n();
  return <Field label={t("invite.expires")}><Select value={value} onChange={(e) => onChange(e.target.value)} options={["1", "3", "7", "14", "30"].map((d) => ({ value: d, label: t("invite.days", { count: Number(d) }) }))} /></Field>;
}

/** Creates an account for each address and emails a link. */
export function InvitePeople({ departments, onClose }: { departments: Department[]; onClose: () => void }) {
  const { t, lang } = useI18n();
  const can = useCan();
  const names = useNames();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [emails, setEmails] = useState<string[]>([]);
  const [text, setText] = useState("");
  const [form, setForm] = useState({ departmentId: "", groupId: "", days: "7" });
  const [groups, setGroups] = useState<GroupRow[]>([]);
  const input = useRef<HTMLTextAreaElement>(null);
  const mayJoin = can("groups", "change");
  useEffect(() => {
    if (!mayJoin) return;
    const stop = new AbortController();
    api.get<Page<GroupRow>>("/groups", { pageSize: 100 }, stop.signal).then((p) => setGroups(p.items.filter((g) => g.kind === "manual")), () => {});
    return () => stop.abort();
  }, [mayJoin]);

  const all = [...new Set([...emails, ...readEmails(text)])];
  const good = all.filter(isEmail);
  // Someone who is still typing has not made a mistake yet.
  const bad = emails.filter((e) => !isEmail(e));
  const collect = (value: string) => { touch("emails"); setEmails([...new Set([...emails, ...readEmails(value)])]); setText(""); };
  const problem = bad.length ? t("invite.incomplete", { email: bad[0]! }) : all.length > MAX ? t("invite.tooMany", { max: MAX }) : fieldError("emails");
  const ready = good.length > 0 && good.length === all.length && all.length <= MAX;

  const submit = async () => {
    if (!ready) return;
    type Result = { invited: number; skipped: string[] };
    const done = await run<Result>(
      () => api.post<Result>("/invitations", { emails: good, departmentId: form.departmentId || null, groupId: form.groupId || null, days: Number(form.days) }),
      (r) => [t("invite.onTheWay", { count: r.invited }), r.skipped.length > 0 && t("invite.skipped", { count: r.skipped.length })].filter(Boolean).join(" "),
    );
    if (done) onClose();
  };

  return (
    <Dialog width={560} title={t("invite.title")} description={t("invite.hint", { max: MAX })} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" icon="send" loading={busy} disabled={!ready}>{t("invite.send", { count: good.length })}</Button></>}>
      {failure}
      <div>
        <div className="flex min-h-120 cursor-text flex-wrap content-start gap-6 rounded-md p-12 ring-1 ring-inset ring-line-2 focus-within:ring-2 focus-within:ring-lav-deep" onClick={(e) => { if (e.target === e.currentTarget) input.current?.focus(); }}>
          {emails.map((e) => (
            <span key={e} className={`inline-flex h-26 max-w-full items-center gap-4 rounded-pill ps-10 pe-4 text-caption ${isEmail(e) ? "bg-lav-soft text-violet" : "bg-bad-bg text-bad"}`}>
              <bdi dir="ltr" className="truncate">{e}</bdi>
              <button type="button" aria-label={t("picker.remove", { name: e })} onClick={() => { setEmails(emails.filter((x) => x !== e)); input.current?.focus(); }} className="flex size-20 shrink-0 items-center justify-center rounded-pill"><Icon name="x" size={12} /></button>
            </span>
          ))}
          <textarea ref={input} autoFocus data-autofocus rows={1} dir="ltr" aria-label={t("invite.addresses")} aria-invalid={Boolean(problem) || undefined} aria-describedby="invite-problem" value={text}
            className="h-26 min-w-200 flex-1 resize-none bg-transparent py-2 text-small outline-none rtl:text-right"
            onChange={(e) => { const v = e.target.value; if (/[\s,;،؛]$/.test(v) && v.includes("@")) collect(v); else setText(v); }}
            onPaste={(e) => { e.preventDefault(); collect(`${text} ${e.clipboardData.getData("text")}`); }}
            onBlur={() => { if (text.trim()) collect(text); }}
            onKeyDown={(e) => {
              if (e.key === "Enter") { e.preventDefault(); if (text.trim()) collect(text); }
              else if (e.key === "Backspace" && !text && emails.length) { e.preventDefault(); setEmails(emails.slice(0, -1)); }
            }} />
        </div>
        <p id="invite-problem" role="status" className="mt-8 text-caption text-bad empty:hidden">{problem}</p>
      </div>
      <div className="grid gap-16 md:grid-cols-2">
        <Field label={t("people.department")} error={fieldError("departmentId")}><Select value={form.departmentId} onChange={(e) => { touch("departmentId"); setForm({ ...form, departmentId: e.target.value }); }} options={departmentOptions(departments, lang, t("people.noDepartment"))} /></Field>
        {groups.length > 0 && <Field label={t("invite.group")}><Select value={form.groupId} onChange={(e) => setForm({ ...form, groupId: e.target.value })} options={[{ value: "", label: t("invite.noGroup") }, ...groups.map((g) => ({ value: g.id, label: names.group(g) }))]} /></Field>}
        <Days value={form.days} onChange={(days) => setForm({ ...form, days })} />
      </div>
    </Dialog>
  );
}

/** Sends a link to someone whose account exists already. */
export function InvitePerson({ person, onClose }: { person: Omit<PersonRow, "roles">; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const [days, setDays] = useState("7");
  const submit = async () => { if (await run(() => api.post(`/people/${person.id}/invite`, { days: Number(days) }), t("invite.onTheWay", { count: 1 }))) onClose(); };
  return (
    <Dialog icon="send" tone="lav" title={t("invite.one", { name: fullName(person) })} description={t("invite.oneHint", { email: person.email })} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" icon="send" loading={busy}>{t("invite.send", { count: 1 })}</Button></>}>
      {failure}
      <Days value={days} onChange={setDays} />
    </Dialog>
  );
}
