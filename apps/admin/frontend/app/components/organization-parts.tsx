import { useState, type ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Dialog, Drawer, Field, PageTitle, Select, Tabs, TextInput } from "@riwaq/ui";
import { api, type Department, type Organization } from "../lib/api";
import { departmentTree, flatten } from "../lib/departments";
import { toBytes, toGb } from "../lib/gb";
import { useAction } from "../lib/use-action";
import { Header } from "./header";
import { departmentOptions, Picker, useNames, type Pick } from "./people-parts";

export function OrganizationHeader({ organization, actions }: { organization: Organization; actions?: ReactNode }) {
  const { t } = useI18n();
  const names = useNames();
  return (
    <>
      <title>{`${t("org.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={names.department(organization)} /></Header>
      <Tabs label={t("org.title")} actions={actions} items={[
        { to: "/organization", label: t("org.overview"), end: true },
        { to: "/organization/structure", label: t("org.structure") },
        { to: "/organization/departments", label: t("org.departments") },
      ]} />
    </>
  );
}

/** Adds a department, or changes one when `department` is given. */
export function DepartmentForm({ department, departments, parentId, onClose }: { department?: Department; departments: Department[]; parentId?: string; onClose: () => void }) {
  const { t, lang } = useI18n();
  const names = useNames();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [form, setForm] = useState({
    nameEn: department?.nameEn ?? "", nameAr: department?.nameAr ?? "", parentId: (department ? department.parentId : parentId) ?? "", quota: toGb(department?.quotaBytes),
  });
  const [manager, setManager] = useState<Pick[]>(department?.managerId ? [{ kind: "person", id: department.managerId, title: department.managerName, sub: "" }] : []);
  const change = (patch: Partial<typeof form>) => { Object.keys(patch).forEach(touch); setForm({ ...form, ...patch }); };
  // A department can't move below itself.
  const own = new Set(flatten(departmentTree(departments)).filter((n) => n.id === department?.id).flatMap((n) => [n.id, ...flatten(n.below).map((b) => b.id)]));

  const submit = async () => {
    const body = { nameEn: form.nameEn, nameAr: form.nameAr, parentId: form.parentId || null, managerId: manager[0]?.id ?? null, quotaBytes: toBytes(form.quota) };
    const name = lang === "ar" ? form.nameAr : form.nameEn;
    if (await (department ? run(() => api.put(`/departments/${department.id}`, body), t("people.saved")) : run(() => api.post("/departments", body), t("people.added", { name })))) onClose();
  };
  return (
    <Drawer title={department ? names.department(department) : t("org.add")} description={department ? undefined : t("org.addHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{department ? t("shell.save") : t("org.add")}</Button></>}>
      {failure}
      <Field label={t("org.nameEn")} error={fieldError("nameEn")}><TextInput value={form.nameEn} onChange={(e) => change({ nameEn: e.target.value })} autoFocus /></Field>
      <Field label={t("org.nameAr")} error={fieldError("nameAr")}><TextInput dir="rtl" lang="ar" value={form.nameAr} onChange={(e) => change({ nameAr: e.target.value })} /></Field>
      <Field label={t("org.parent")} error={fieldError("parentId")}>
        <Select value={form.parentId} onChange={(e) => change({ parentId: e.target.value })} options={departmentOptions(departments.filter((d) => !own.has(d.id)), lang, t("org.topLevel"))} />
      </Field>
      <section>
        <h3 className="mb-6 text-small text-muted">{t("org.manager")}</h3>
        <Picker picked={manager} onChange={(p) => { touch("managerId"); setManager(p); }} />
        {fieldError("managerId") && <p role="alert" className="mt-6 text-small text-bad">{fieldError("managerId")}</p>}
      </section>
      <Field label={t("org.quota")} error={fieldError("quotaBytes")} hint={t("groups.quotaHint")}>
        <TextInput ltr inputMode="decimal" value={form.quota} onChange={(e) => { touch("quotaBytes"); change({ quota: e.target.value }); }} />
      </Field>
    </Drawer>
  );
}

export function DeleteDepartment({ department, onClose }: { department: Department; onClose: () => void }) {
  const { t } = useI18n();
  const name = useNames().department(department);
  const { busy, run, failure } = useAction("inline");
  const submit = async () => { if (await run(() => api.delete(`/departments/${department.id}`), t("groups.deleted", { name }))) onClose(); };
  return (
    <Dialog icon="trash-2" tone="bad" title={t("groups.deleteTitle", { name })} description={t("org.deleteHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("org.delete")}</Button></>}>{failure}</Dialog>
  );
}
