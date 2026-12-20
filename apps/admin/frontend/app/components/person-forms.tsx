import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Dialog, Drawer, Field, Select, TextInput, type Tone } from "@riwaq/ui";
import { api, type Department, type PersonRow, type PersonStatus } from "../lib/api";
import { fullName } from "../lib/full-name";
import { useAction } from "../lib/use-action";
import { departmentOptions } from "./people-parts";

type Person = Omit<PersonRow, "roles">;

export const STATUS_TONE: Record<PersonStatus, Tone> = { active: "ok", invited: "info", suspended: "neutral", deleted: "bad" };

export function PersonForm({ person, departments, onClose }: { person?: Person; departments: Department[]; onClose: () => void }) {
  const { t, lang } = useI18n();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [form, setForm] = useState({
    firstName: person?.firstName ?? "", lastName: person?.lastName ?? "", email: person?.email ?? "", jobTitle: person?.jobTitle ?? "", departmentId: person?.departmentId ?? "",
  });
  const set = (key: keyof typeof form) => (e: { target: { value: string } }) => { touch(key); setForm({ ...form, [key]: e.target.value }); };
  const managed = person?.source === "directory";

  const submit = async () => {
    const changes = { ...form, departmentId: form.departmentId || null };
    const saved = await run(async () => {
      if (!person) return api.post("/people", changes);
      // Keep what this form does not show.
      const { lang: language, quotaBytes } = await api.get<{ lang: string | null; quotaBytes: number | null }>(`/people/${person.id}`);
      return api.put(`/people/${person.id}`, { ...changes, lang: language, quotaBytes });
    }, person ? t("people.saved") : t("people.added", { name: `${form.firstName} ${form.lastName}` }));
    if (saved) onClose();
  };

  return (
    <Drawer title={person ? fullName(person) : t("people.add")} description={managed ? t("people.directoryHint") : undefined} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{person ? t("shell.save") : t("people.addSubmit")}</Button></>}>
      {failure}
      <div className="grid gap-16 md:grid-cols-2">
        <Field label={t("people.firstName")} error={fieldError("firstName")}><TextInput value={form.firstName} onChange={set("firstName")} disabled={managed} autoFocus /></Field>
        <Field label={t("people.lastName")} error={fieldError("lastName")}><TextInput value={form.lastName} onChange={set("lastName")} disabled={managed} /></Field>
      </div>
      <Field label={t("people.email")} error={fieldError("email")}><TextInput ltr type="email" value={form.email} onChange={set("email")} disabled={managed} /></Field>
      <div className="grid gap-16 md:grid-cols-2">
        <Field label={t("people.department")} error={fieldError("departmentId")}>
          <Select value={form.departmentId} onChange={set("departmentId")} options={departmentOptions(departments, lang, t("people.noDepartment"))} />
        </Field>
        <Field label={t("people.jobTitle")} error={fieldError("jobTitle")}><TextInput value={form.jobTitle} onChange={set("jobTitle")} /></Field>
      </div>
    </Drawer>
  );
}

export function SuspendPerson({ person, onClose }: { person: Person; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [reason, setReason] = useState("");
  const name = fullName(person);
  const submit = async () => { if (await run(() => api.post(`/people/${person.id}/suspend`, { reason }), t("people.suspended", { name }))) onClose(); };
  return (
    <Dialog icon="user-x" tone="warn" title={t("people.suspendTitle", { name })} description={t("people.suspendHint", { name })} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("people.suspend")}</Button></>}>
      {failure}
      <Field label={t("people.reason")} error={fieldError("reason")}><TextInput value={reason} onChange={(e) => { touch("reason"); setReason(e.target.value); }} maxLength={300} autoFocus /></Field>
    </Dialog>
  );
}

export function DeletePerson({ person, onClose }: { person: Person; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const [typed, setTyped] = useState("");
  const matches = typed.trim().toLowerCase() === person.email;
  const submit = async () => { if (matches && await run(() => api.post(`/people/${person.id}/delete`, {}), t("people.deleted", { name: fullName(person) }))) onClose(); };
  return (
    <Dialog icon="trash-2" tone="bad" width={520} title={t("people.deleteTitle", { name: fullName(person) })} description={t("people.deleteHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy} disabled={!matches}>{t("people.delete")}</Button></>}>
      {failure}
      <Field label={t("people.confirmEmail", { email: person.email })}><TextInput ltr value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" autoFocus /></Field>
    </Dialog>
  );
}
