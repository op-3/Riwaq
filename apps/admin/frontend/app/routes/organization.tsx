import { useState } from "react";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Button, ButtonLink, Card, DataList, Drawer, Field, IconTile, Segmented, Select, StatTile, Table, TextInput, TwoLine } from "@riwaq/ui";
import { OrganizationHeader } from "../components/organization-parts";
import { useNames } from "../components/people-parts";
import { api, type Assignment, type Department, type Organization, type PersonRow } from "../lib/api";
import { departmentTree, flatten } from "../lib/departments";
import { toBytes, toGb } from "../lib/gb";
import { useCan, useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/organization";

export async function clientLoader({ request: { signal } }: Route.ClientLoaderArgs) {
  const count = (status?: string) => api.get<Page<PersonRow>>("/people", { pageSize: 1, status }, signal).then((p) => p.total, () => null);
  const [organization, departments, people, invited, admins] = await Promise.all([
    api.get<Organization>("/organization", undefined, signal),
    api.get<Page<Department>>("/departments", undefined, signal),
    count(), count("invited"),
    api.get<Page<Assignment>>("/role-assignments", undefined, signal).then((p) => p.items, () => null), // Needs the right to see roles.
  ]);
  return { organization, departments: departments.items, people, invited, admins };
}

const zoneLabel = (zone: string) => `${zone.replaceAll("_", " ")} (${new Intl.DateTimeFormat("en", { timeZone: zone, timeZoneName: "shortOffset" }).formatToParts().find((p) => p.type === "timeZoneName")?.value.replace("GMT", "UTC") ?? ""})`;

export default function OrganizationOverview({ loaderData }: Route.ComponentProps) {
  const { organization: o, departments, people, invited, admins } = loaderData;
  const { t, format } = useI18n();
  const can = useCan();
  const me = useMe();
  const names = useNames();
  const [editing, setEditing] = useState(false);
  const levels = Math.max(0, ...flatten(departmentTree(departments)).map((d) => d.level));
  const unset = <span className="text-muted">{t("org.notSet")}</span>;
  return (
    <>
      <OrganizationHeader organization={o} actions={me.permissions.organization?.change === "all" && <Button icon="pencil" onClick={() => setEditing(true)}>{t("org.edit")}</Button>} />
      <div className="grid gap-16 lg:grid-cols-[1fr_400px]">
        <section className="relative flex min-h-242 flex-col overflow-hidden rounded-lg bg-ink p-24 text-on-dark">
          <IconTile icon="building-2" size={56} tone="strong" />
          <h2 className="relative mt-22 text-page"><bdi>{names.department(o)}</bdi></h2>
          <p className="relative text-small text-on-dark-muted">{o.domain && <><bdi>{o.domain}</bdi> · </>}{t("org.created", { date: format.date(o.createdAt) })}</p>
          <Arches />
        </section>
        <Card title={t("org.information")}>
          <DataList rows={[
            [t("org.legalName"), o.legalName || unset], [t("org.language"), t(`org.langs.${o.defaultLang}`)], [t("org.timeZone"), zoneLabel(o.timeZone)],
            [t("org.domain"), o.domain || unset], [t("org.support"), o.supportEmail || unset],
          ]} />
        </Card>
      </div>
      <div className="my-16 grid gap-16 md:grid-cols-3">
        <StatTile label={t("people.title")} value={people === null ? "–" : format.number(people)} note={invited === null ? t("org.peopleHidden") : t("org.invited", { count: invited })} />
        <StatTile label={t("org.departments")} value={format.number(departments.length)} note={levels ? t("org.levels", { count: levels }) : undefined} />
        <StatTile label={t("org.quota")} value={o.quotaBytes ? format.bytes(o.quotaBytes) : t("org.noLimit")} />
      </div>
      {admins && (
        <Card title={t("org.admins")} action={can("roles", "change") && <ButtonLink kind="secondary" icon="user-plus" to="/roles">{t("rolesPage.assign")}</ButtonLink>}>
          <Table flat label={t("org.admins")} rows={admins} rowKey={(a) => a.id} empty={null} columns={[
            { key: "name", header: t("people.name"), cell: (a) => <TwoLine title={a.holder} lead={a.userId ? <Avatar name={a.holder} size={34} /> : <IconTile icon="users" size={34} />} /> },
            { key: "role", header: t("people.role"), cell: (a) => <bdi>{names.role({ key: a.roleKey, name: a.roleName })}</bdi> },
            { key: "scope", header: t("rolesPage.appliesTo"), secondary: true, cell: (a) => { const d = departments.find((x) => x.id === a.departmentId); return <span className="text-muted">{a.departmentId ? (d ? names.department(d) : t("scope.one")) : t("scope.all")}</span>; } },
          ]} />
        </Card>
      )}
      {editing && <EditOrganization organization={o} onClose={() => setEditing(false)} />}
    </>
  );
}

/** The brand pattern: nested arches along the bottom edge. */
function Arches() {
  const sets = [["#c3b7ee", "#a798df", "#8c7bd0"], ["#f2c6e4", "#fceaf7", "#ffffff"], ["#c3b7ee", "#9282cb", "#1e1e20"], ["#e8d0ea", "#f2c6e4", "#dd9dcb"], ["#c3b7ee", "#a798df", "#8c7bd0"]];
  return (
    <svg aria-hidden viewBox="0 0 290 102" className="pointer-events-none absolute end-6 bottom-0 w-290 max-w-[60%] max-md:opacity-40">
      {sets.map((colors, i) => colors.map((c, j) => {
        const w = [53, 39, 23][j]!, x = i * 59 + (53 - w) / 2, top = [0, 14, 29][j]!;
        return <path key={`${i}${j}`} fill={c} d={`M${x} 102V${top + w / 2}a${w / 2} ${w / 2} 0 0 1 ${w} 0V102z`} />;
      }))}
    </svg>
  );
}

function EditOrganization({ organization: o, onClose }: { organization: Organization; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [form, setForm] = useState({ nameEn: o.nameEn, nameAr: o.nameAr, legalName: o.legalName, domain: o.domain, supportEmail: o.supportEmail, defaultLang: o.defaultLang, timeZone: o.timeZone });
  const [quota, setQuota] = useState(toGb(o.quotaBytes));
  const change = (patch: Partial<typeof form>) => { Object.keys(patch).forEach(touch); setForm({ ...form, ...patch }); };
  const zones = [...new Set([o.timeZone, "UTC", ...Intl.supportedValuesOf("timeZone")])];
  const submit = async () => { if (await run(() => api.put("/organization", { ...form, quotaBytes: toBytes(quota) }), t("people.saved"))) onClose(); };
  return (
    <Drawer title={t("org.edit")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("shell.save")}</Button></>}>
      {failure}
      <Field label={t("org.nameEn")} error={fieldError("nameEn")}><TextInput value={form.nameEn} onChange={(e) => change({ nameEn: e.target.value })} /></Field>
      <Field label={t("org.nameAr")} error={fieldError("nameAr")}><TextInput dir="rtl" lang="ar" value={form.nameAr} onChange={(e) => change({ nameAr: e.target.value })} /></Field>
      <Field label={t("org.legalName")} error={fieldError("legalName")}><TextInput value={form.legalName} onChange={(e) => change({ legalName: e.target.value })} /></Field>
      <div className="grid gap-16 md:grid-cols-2">
        <Field label={t("org.domain")} error={fieldError("domain")}><TextInput ltr value={form.domain} onChange={(e) => change({ domain: e.target.value.trim() })} /></Field>
        <Field label={t("org.support")} error={fieldError("supportEmail")}><TextInput ltr type="email" value={form.supportEmail} onChange={(e) => change({ supportEmail: e.target.value.trim() })} /></Field>
      </div>
      <div><p className="mb-6 text-small text-muted">{t("org.language")}</p><Segmented label={t("org.language")} value={form.defaultLang} onChange={(defaultLang) => change({ defaultLang })} options={(["ar", "en"] as const).map((l) => ({ value: l, label: t(`org.langs.${l}`) }))} /></div>
      <Field label={t("org.timeZone")} error={fieldError("timeZone")}><Select value={form.timeZone} onChange={(e) => change({ timeZone: e.target.value })} options={zones.map((z) => ({ value: z, label: z.replaceAll("_", " ") }))} /></Field>
      <Field label={t("org.quota")} error={fieldError("quotaBytes")} hint={t("org.quotaHint")}><TextInput ltr inputMode="decimal" value={quota} onChange={(e) => { touch("quotaBytes"); setQuota(e.target.value); }} /></Field>
    </Drawer>
  );
}
