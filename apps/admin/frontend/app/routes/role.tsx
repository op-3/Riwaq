import { useState } from "react";
import { useNavigate } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Avatar, Badge, Button, Card, cx, Dialog, Field, Icon, IconButton, IconTile, PageTitle, Select, SettingRow, Switch, TextInput, TwoLine, type IconName } from "@riwaq/ui";
import { Header } from "../components/header";
import { departmentOptions, Picker, useNames, type Pick } from "../components/people-parts";
import { api, type Action, type Assignment, type Department, type RoleDetail } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/role";

const AREAS = ["organization", "people", "groups", "roles", "signin", "security", "apps", "drive", "meet", "monitoring", "logs", "audit", "updates", "agent", "backup", "settings"] as const;
const ACTIONS: Action[] = ["view", "change", "create", "delete"];
type Scope = "all" | "department";
type Matrix = Record<string, Scope | undefined>; // "people.view" to its reach

export async function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  const isNew = params.id === "new";
  const [role, assignments, departments] = await Promise.all([
    isNew ? null : api.get<RoleDetail>(`/roles/${params.id}`, undefined, request.signal),
    isNew ? { items: [] as Assignment[] } : api.get<Page<Assignment>>("/role-assignments", { roleId: params.id }, request.signal),
    api.get<Page<Department>>("/departments", undefined, request.signal).catch(() => ({ items: [] as Department[] })),
  ]);
  return { role, assignments: assignments.items, departments: departments.items };
}

export default function RolePage({ loaderData, params }: Route.ComponentProps) {
  return <RoleEditor key={params.id} {...loaderData} />; // A new key drops unsaved edits when another role opens.
}

function RoleEditor({ role, assignments, departments }: { role: RoleDetail | null; assignments: Assignment[]; departments: Department[] }) {
  const { t, format, lang } = useI18n();
  const can = useCan();
  const names = useNames();
  const navigate = useNavigate();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const holders = useAction();
  const [name, setName] = useState(role?.name ?? "");
  const [fresh, setFresh] = useState(role?.requireFreshSignin ?? false);
  const [trusted, setTrusted] = useState(role?.trustedNetworkOnly ?? false);
  const [matrix, setMatrix] = useState<Matrix>(() => Object.fromEntries((role?.permissions ?? []).map((p) => [`${p.area}.${p.action}`, p.scope])));
  const [open, setOpen] = useState<"assign" | "delete" | null>(null);
  const editable = !role?.key && can("roles", role ? "change" : "create");
  const title = role ? names.role(role) : t("rolesPage.new");

  const set = (area: string, action: Action) => {
    touch("permissions");
    setMatrix((m) => {
      const key = `${area}.${action}`, next = { ...m, [key]: ({ none: "all", all: "department", department: undefined } as const)[m[key] ?? "none"] };
      // Nobody can change what they can't see, so a permission brings "view" along.
      if (action !== "view" && next[key] && !next[`${area}.view`]) next[`${area}.view`] = next[key];
      if (action === "view" && !next[key]) for (const a of ACTIONS) next[`${area}.${a}`] = undefined;
      return next;
    });
  };

  const save = async () => {
    const permissions = Object.entries(matrix).filter(([, scope]) => scope).map(([key, scope]) => { const [area, action] = key.split("."); return { area, action, scope }; });
    const body = { name, requireFreshSignin: fresh, trustedNetworkOnly: trusted, permissions };
    let created: RoleDetail | undefined;
    const ok = await run(async () => { if (role) await api.put(`/roles/${role.id}`, body); else created = await api.post<RoleDetail>("/roles", body); }, t("rolesPage.saved"));
    if (ok && created) void navigate(`/roles/${created.id}`, { replace: true });
  };

  const areas = (test: (area: string) => boolean) => AREAS.filter(test).map((a) => t(`areas.${a}`)).join(lang === "ar" ? "، " : ", ");
  const manages = areas((a) => ACTIONS.some((x) => x !== "view" && matrix[`${a}.${x}`]));
  const views = areas((a) => Boolean(matrix[`${a}.view`]) && !ACTIONS.some((x) => x !== "view" && matrix[`${a}.${x}`]));

  return (
    <>
      <title>{`${title} · Riwaq Admin`}</title>
      <Header><PageTitle title={title} parent={{ to: "/roles", label: t("rolesPage.title") }} badge={role && <Badge tone={role.key ? "neutral" : "info"}>{t(role.key ? "rolesPage.builtIn" : "rolesPage.customBadge")}</Badge>} /></Header>
      <div className="mb-18 flex flex-wrap justify-end gap-8">
        {role && !role.key && can("roles", "delete") && <Button kind="secondary" icon="trash-2" onClick={() => setOpen("delete")}>{t("rolesPage.delete")}</Button>}
        {role && can("roles", "change") && <Button kind="secondary" icon="user-plus" onClick={() => setOpen("assign")}>{t("rolesPage.assign")}</Button>}
        {editable && <Button loading={busy} onClick={save}>{t("rolesPage.save")}</Button>}
      </div>
      {failure && <div className="mb-16">{failure}</div>}
      {fieldError("permissions") && <div className="mb-16"><Alert tone="bad" title={t("rolesPage.permissionsRequired")} /></div>}

      <div className="grid items-start gap-16 lg:grid-cols-[1fr_330px]">
        <div className="overflow-x-auto rounded-lg bg-surface">
          <table className="w-full text-small">
            <thead><tr className="h-54 bg-ink text-on-dark"><th scope="col" className="ps-20 text-start font-medium">{t("rolesPage.area")}</th>{ACTIONS.map((a) => <th key={a} scope="col" className="w-112 px-4 font-normal max-md:w-60 max-md:text-caption">{t(`actions.${a}`)}</th>)}</tr></thead>
            <tbody>
              {AREAS.map((area) => (
                <tr key={area} className="h-58 border-b border-line">
                  <th scope="row" className="ps-20 text-start font-medium">{t(`areas.${area}`)}</th>
                  {ACTIONS.map((action) => <td key={action} className="text-center"><Cell scope={matrix[`${area}.${action}`]} label={`${t(`areas.${area}`)}, ${t(`actions.${action}`)}`} onClick={editable ? () => set(area, action) : undefined} /></td>)}
                </tr>
              ))}
              <tr className="h-58">
                <th scope="row" className="ps-20 text-start font-medium">{t("areas.privateFiles")}</th>
                {ACTIONS.map((a) => <td key={a} className="text-center"><span role="img" aria-label={t("scope.blocked")} className="inline-flex size-34 items-center justify-center rounded-md border-1 border-dashed border-line-2 bg-subtle text-muted"><Icon name="lock" size={16} /></span></td>)}
              </tr>
            </tbody>
          </table>
          <ul className="flex flex-wrap gap-x-22 gap-y-8 bg-subtle px-20 py-14 text-caption text-muted">
            {([["check", "allowed"], ["eye", "own"], ["minus", "none"], ["lock", "blocked"]] as [IconName, string][]).map(([icon, key]) => <li key={key} className="flex items-center gap-6"><Icon name={icon} size={14} />{t(`scope.${key}`)}</li>)}
          </ul>
        </div>

        <div className="flex flex-col gap-16">
          <Card>
            {!role?.key && <Field label={t("rolesPage.name")} error={fieldError("name")} className="mb-18"><TextInput value={name} disabled={!editable} onChange={(e) => { touch("name"); setName(e.target.value); }} /></Field>}
            <SettingRow title={t("rolesPage.fresh")} hint={t("rolesPage.freshHint")}><Switch label={t("rolesPage.fresh")} checked={fresh} disabled={!editable} onChange={setFresh} /></SettingRow>
            <SettingRow title={t("rolesPage.trusted")} hint={fieldError("trustedNetworkOnly") ?? t("rolesPage.trustedHint")}><Switch label={t("rolesPage.trusted")} checked={trusted} disabled={!editable} onChange={(v) => { touch("trustedNetworkOnly"); setTrusted(v); }} /></SettingRow>
          </Card>
          <Alert title={t("rolesPage.plain")}>
            {manages && <p>{t("rolesPage.manages")} {manages}.</p>}
            {views && <p>{t("rolesPage.views")} {views}.</p>}
            <p>{t("rolesPage.neverPrivate")}</p>
          </Alert>
          {role && (
            <Card title={t("rolesPage.holders")}>
              {assignments.length === 0 ? <p className="text-small text-muted">{t("rolesPage.noHolders")}</p> : (
                <ul className="flex flex-col gap-12">
                  {assignments.map((a) => {
                    const d = departments.find((x) => x.id === a.departmentId);
                    const scope = a.departmentId ? (d ? names.department(d) : t("scope.one")) : t("scope.all");
                    return (
                      <li key={a.id} className="flex items-center justify-between gap-8">
                        <TwoLine lead={a.userId ? <Avatar name={a.holder} size={34} /> : <IconTile icon="users" size={34} />} title={a.holder} sub={a.endsAt ? `${scope} · ${t("rolesPage.until", { date: format.date(new Date(a.endsAt)) })}` : scope} />
                        {can("roles", "change") && <IconButton kind="ghost" size={32} icon="x" label={t("rolesPage.unassign", { name: a.holder })} disabled={holders.busy}
                          onClick={() => void holders.run(() => api.delete(`/role-assignments/${a.id}`), t("rolesPage.unassigned", { name: a.holder }))} />}
                      </li>
                    );
                  })}
                </ul>
              )}
            </Card>
          )}
        </div>
      </div>
      {open === "assign" && role && <Assign role={role} departments={departments} onClose={() => setOpen(null)} />}
      {open === "delete" && role && <DeleteRole role={role} onClose={() => setOpen(null)} onDeleted={() => void navigate("/roles")} />}
    </>
  );
}

function Cell({ scope, label, onClick }: { scope?: Scope; label: string; onClick?: () => void }) {
  const { t } = useI18n();
  const [icon, state, look] = ({ all: ["check", "allowed", "bg-lav"], department: ["eye", "own", "bg-lav-soft text-violet"], none: ["minus", "none", "bg-subtle text-faint"] } as const)[scope ?? "none"];
  const full = `${label}: ${t(`scope.${state}`)}`;
  const box = cx("inline-flex size-34 items-center justify-center rounded-md", look);
  return onClick
    ? <button type="button" aria-label={full} title={t(`scope.${state}`)} onClick={onClick} className={cx(box, "hover:ring-2 hover:ring-inset hover:ring-lav-deep")}><Icon name={icon} size={16} /></button>
    : <span role="img" aria-label={full} className={box}><Icon name={icon} size={16} /></span>;
}

function Assign({ role, departments, onClose }: { role: RoleDetail; departments: Department[]; onClose: () => void }) {
  const { t, lang } = useI18n();
  const names = useNames();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [picked, setPicked] = useState<Pick[]>([]);
  const [departmentId, setDepartment] = useState("");
  const [ends, setEnds] = useState("");
  const [reason, setReason] = useState("");
  const who = picked[0];
  const submit = async () => {
    const body = {
      roleId: role.id, userId: who?.kind === "person" ? who.id : null, groupId: who?.kind === "group" ? who.id : null, departmentId: departmentId || null,
      endsAt: ends ? new Date(`${ends}T23:59:59`).toISOString() : null, reason, // The last day still counts.
    };
    if (await run(() => api.post("/role-assignments", body), t("rolesPage.assigned", { name: who?.title ?? "" }))) onClose();
  };
  return (
    <Dialog width={520} title={t("rolesPage.assignTitle", { role: names.role(role) })} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy} disabled={!who}>{t("rolesPage.assign")}</Button></>}>
      {failure}
      {fieldError("holder") && <p role="alert" className="text-small text-bad">{fieldError("holder")}</p>}
      <Picker groups picked={picked} onChange={(p) => { touch("holder"); setPicked(p); }} />
      <div className="grid gap-16 md:grid-cols-2">
        <Field label={t("rolesPage.appliesTo")} error={fieldError("departmentId")}><Select value={departmentId} onChange={(e) => { touch("departmentId"); setDepartment(e.target.value); }} options={departmentOptions(departments, lang, t("scope.all"))} /></Field>
        <Field label={t("rolesPage.ends")} error={fieldError("endsAt")}><TextInput type="date" ltr value={ends} onChange={(e) => { touch("endsAt"); setEnds(e.target.value); }} /></Field>
      </div>
      <Field label={t("rolesPage.reason")} error={fieldError("reason")}><TextInput value={reason} maxLength={300} onChange={(e) => setReason(e.target.value)} /></Field>
    </Dialog>
  );
}

function DeleteRole({ role, onClose, onDeleted }: { role: RoleDetail; onClose: () => void; onDeleted: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const submit = async () => { if (await run(async () => { await api.delete(`/roles/${role.id}`); onDeleted(); }, t("rolesPage.deleted", { name: role.name }))) onClose(); };
  return (
    <Dialog icon="trash-2" tone="bad" title={t("rolesPage.deleteTitle", { name: role.name })} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("rolesPage.delete")}</Button></>}>{failure}</Dialog>
  );
}
