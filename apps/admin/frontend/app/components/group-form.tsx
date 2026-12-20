import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, ChoiceCard, Drawer, Field, Select, TextInput } from "@riwaq/ui";
import { api, type Department, type Group } from "../lib/api";
import { toBytes, toGb } from "../lib/gb";
import { useAction } from "../lib/use-action";
import { departmentOptions, Picker, useNames, type Pick } from "./people-parts";

/** Creates a group, or changes one when `group` is given. Members of an existing group are managed on its page. */
export function GroupForm({ group, departments, onClose }: { group?: Group; departments: Department[]; onClose: () => void }) {
  const { t, lang } = useI18n();
  const names = useNames();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [form, setForm] = useState({
    name: group?.name ?? "", description: group?.description ?? "", kind: group?.kind ?? "manual", departmentId: group?.departmentId ?? "",
    quota: toGb(group?.quotaBytes),
  });
  const [managers, setManagers] = useState<Pick[]>([]);
  const [members, setMembers] = useState<Pick[]>([]);
  const change = (patch: Partial<typeof form>) => { Object.keys(patch).forEach(touch); setForm({ ...form, ...patch }); };
  const everyone = form.kind === "everyone";
  const byHand = form.kind === "manual";

  const submit = async () => {
    const body = {
      name: form.name, description: form.description, kind: form.kind, departmentId: form.departmentId || null, parentId: group?.parentId ?? null,
      quotaBytes: toBytes(form.quota), canRequestMore: group?.canRequestMore ?? false,
    };
    const ids = (list: Pick[]) => list.map((p) => p.id);
    const saved = group
      ? await run(() => api.put(`/groups/${group.id}`, body), t("people.saved"))
      : await run(() => api.post("/groups", { ...body, ...(byHand ? { managers: ids(managers), members: ids(members) } : {}) }), t("groups.created", { name: form.name }));
    if (saved) onClose();
  };

  return (
    <Drawer title={group ? names.group(group) : t("groups.newTitle")} description={group ? undefined : t("groups.newHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{group ? t("shell.save") : t("groups.create")}</Button></>}>
      {failure}
      {!everyone && <Field label={t("groups.name")} error={fieldError("name")}><TextInput value={form.name} onChange={(e) => change({ name: e.target.value })} autoFocus /></Field>}
      <Field label={t("groups.description")} error={fieldError("description")}><TextInput value={form.description} onChange={(e) => change({ description: e.target.value })} /></Field>
      {!everyone && (
        <fieldset className="flex flex-col gap-12">
          <legend className="mb-6 text-small text-muted">{t("groups.membership")}</legend>
          <ChoiceCard name="kind" checked={byHand} onChange={() => change({ kind: "manual" })} title={t("groups.byHand")} hint={t("groups.byHandHint")} />
          <ChoiceCard name="kind" checked={form.kind === "department"} onChange={() => change({ kind: "department" })} title={t("groups.byRule")} hint={t("groups.byRuleHint")} />
        </fieldset>
      )}
      {!everyone && (
        <Field label={t(byHand ? "groups.belongsTo" : "people.department")} error={fieldError("departmentId")} hint={byHand ? t("groups.belongsToHint") : undefined}>
          <Select value={form.departmentId} onChange={(e) => change({ departmentId: e.target.value })} options={departmentOptions(departments, lang, t(byHand ? "scope.all" : "groups.chooseDepartment"))} />
        </Field>
      )}
      {!group && byHand && (
        <>
          <section><h3 className="mb-6 text-small text-muted">{t("groups.managers")}</h3><Picker multiple picked={managers} onChange={setManagers} exclude={members.map((m) => m.id)} /></section>
          <section><h3 className="mb-6 text-small text-muted">{t("groups.members")}</h3><Picker multiple picked={members} onChange={setMembers} exclude={managers.map((m) => m.id)} /></section>
        </>
      )}
      {group && (
        <Field label={t("groups.quota")} error={fieldError("quotaBytes")} hint={t("groups.quotaHint")}>
          <TextInput ltr inputMode="decimal" value={form.quota} onChange={(e) => { touch("quotaBytes"); change({ quota: e.target.value }); }} />
        </Field>
      )}
    </Drawer>
  );
}
