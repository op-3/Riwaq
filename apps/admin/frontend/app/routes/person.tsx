import { useState } from "react";
import { Link } from "react-router";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Avatar, Badge, Button, Card, DataList, IconTile, MoreLink, PageTitle, Table, Tabs, TwoLine } from "@riwaq/ui";
import { APP_ICON, useAppNames } from "../components/apps-parts";
import { Header } from "../components/header";
import { useNames } from "../components/people-parts";
import { InvitePerson } from "../components/invite";
import { LockedNotice, ManageTwoStep, PersonSessions, ResetPassword, SignInSecurity } from "../components/person-signin";
import { DeletePerson, PersonForm, STATUS_TONE, SuspendPerson } from "../components/person-forms";
import { useActionName } from "../lib/action-name";
import { api, type Access, type AuditEvent, type Department, type PersonDetail, type PersonSignIn, type Session } from "../lib/api";
import { fullName } from "../lib/full-name";
import { useCan, useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/person";

export async function clientLoader({ params, request: { signal } }: Route.ClientLoaderArgs) {
  const tab = (params as { tab?: string }).tab;
  const [person, access, departments, events, signIn, sessions] = await Promise.all([
    api.get<PersonDetail>(`/people/${params.id}`, undefined, signal),
    api.get<Access>(`/people/${params.id}/access`, undefined, signal),
    api.get<Page<Department>>("/departments", undefined, signal).then((p) => p.items, () => [] as Department[]),
    api.get<{ items: AuditEvent[] }>("/audit", { actorId: params.id, pageSize: 50 }, signal).then((p) => p.items, () => null), // Needs the right to see the audit log.
    api.get<PersonSignIn>(`/people/${params.id}/sign-in`, undefined, signal).catch(() => null), // The rest of the page works while the sign-in service is down.
    tab === "sessions" ? api.get<Page<Session>>(`/people/${params.id}/sessions`, undefined, signal) : null,
  ]);
  return { person, access, departments, events, signIn, sessions };
}

export default function Person({ loaderData: { person, access, departments, events, signIn, sessions }, params }: Route.ComponentProps) {
  const { t, lang, format } = useI18n();
  const can = useCan();
  const me = useMe();
  const names = useNames(), appNames = useAppNames();
  const { busy, run } = useAction();
  const [open, setOpen] = useState<"invite" | "edit" | "suspend" | "delete" | "password" | "twoStep" | null>(null);
  const name = fullName(person), base = `/people/${person.id}`, close = () => setOpen(null);
  const tab = (params as { tab?: string }).tab;
  const changeSignIn = can("people", "change") || me.permissions.signin?.change === "all";
  const others = person.id !== me.id; // The server refuses these for your own account.
  const scope = (id: string | null) => { const d = departments.find((x) => x.id === id); return id ? (d ? names.department(d) : t("scope.one")) : t("scope.all"); };

  return (
    <>
      <title>{`${name} · Riwaq Admin`}</title>
      <Header><PageTitle title={name} parent={{ to: "/people", label: t("people.title") }} /></Header>
      <Tabs label={name} items={[
        { to: base, label: t("person.summary"), end: true },
        ...(access.permissions ? [{ to: `${base}/access`, label: t("person.access") }] : []),
        ...(signIn ? [{ to: `${base}/sessions`, label: t("signIn.sessions") }] : []),
        ...(events ? [{ to: `${base}/activity`, label: t("person.activity") }] : []),
      ]} actions={can("people", "change") && person.status !== "deleted" && <Button icon="pencil" onClick={() => setOpen("edit")}>{t("people.edit")}</Button>} />
      <div className="grid items-start gap-16 lg:grid-cols-[300px_1fr]">
        <Card className="text-center">
          <Avatar name={name} size={88} className="mx-auto" />
          <h2 className="mt-14 text-card"><bdi>{name}</bdi></h2>
          {person.jobTitle && <p className="mt-4 text-small text-muted"><bdi>{person.jobTitle}</bdi></p>}
          <div className="mt-10"><Badge tone={STATUS_TONE[person.status]}>{t(`people.statuses.${person.status}`)}</Badge></div>
          {person.statusReason && <p className="mt-8 text-caption text-muted">{t("person.reasonGiven", { reason: person.statusReason })}</p>}
          <div className="mt-18 border-t border-line pt-16 text-start">
            <DataList rows={[
              [t("people.email"), person.email], [t("people.department"), (lang === "ar" ? person.departmentAr : person.departmentEn) ?? t("people.noDepartment")],
              [t("person.joined"), format.date(person.createdAt)], [t("people.lastSignIn"), person.lastSignInAt ? format.when(person.lastSignInAt) : t("people.never")],
            ]} />
          </div>
          <div className="mt-16 flex flex-col gap-8 border-t border-line pt-16 empty:hidden">
            {can("people", "change") && person.status === "invited" && <Button block kind="secondary" icon="send" onClick={() => setOpen("invite")}>{t(person.invitation ? "invite.again" : "invite.action")}</Button>}
            {changeSignIn && person.status === "active" && person.source === "local" && <Button block kind="secondary" icon="key-round" onClick={() => setOpen("password")}>{t("signIn.reset")}</Button>}
            {others && can("people", "change") && (person.status === "active" || person.status === "invited") && <Button block kind="secondary" icon="user-x" onClick={() => setOpen("suspend")}>{t("people.suspend")}</Button>}
            {others && can("people", "change") && person.status === "suspended" && <Button block kind="secondary" icon="user-check" loading={busy} onClick={() => void run(() => api.post(`${base}/reactivate`, {}), t("people.reactivated", { name }))}>{t("people.reactivate")}</Button>}
            {others && can("people", "delete") && (person.status === "deleted"
              ? <Button block kind="secondary" icon="rotate-ccw" loading={busy} onClick={() => void run(() => api.post(`${base}/restore`, {}), t("people.restored", { name }))}>{t("people.restore")}</Button>
              : <Button block kind="ghost" icon="trash-2" onClick={() => setOpen("delete")}>{t("people.delete")}</Button>)}
          </div>
        </Card>
        <div className="flex min-w-0 flex-col gap-16">
          {person.signInState !== "synced" && <Alert tone={person.signInState === "failing" ? "bad" : "info"} title={t(`person.${person.signInState}`)}>{t(`person.${person.signInState}Hint`)}</Alert>}
          {person.status === "invited" && (
            <Alert tone={person.invitation?.state === "failing" ? "bad" : person.invitation?.state === "expired" ? "warn" : "info"} title={t(`invite.states.${person.invitation?.state ?? "none"}`)}>
              {person.invitation ? t(`invite.stateHints.${person.invitation.state}`, { date: format.date(person.invitation.expiresAt) }) : t("invite.stateHints.none")}
            </Alert>
          )}
          {signIn && <LockedNotice person={person} signIn={signIn} canChange={changeSignIn} />}
          {!tab && (
            <>
              {signIn && person.status !== "deleted" && <SignInSecurity personId={person.id} canChange={changeSignIn} inDirectory={person.source === "directory"} signIn={signIn} onManage={changeSignIn && person.status === "active" ? () => setOpen("twoStep") : undefined} />}
              <div className="grid items-start gap-16 md:grid-cols-2">
                {access.groups && (
                  <Card title={t("groups.title")}>
                    {access.groups.length === 0 ? <p className="text-small text-muted">{t("person.noGroups")}</p> : (
                      <ul className="flex flex-col gap-12">{access.groups.map((g) => (
                        <li key={g.id}><TwoLine lead={<IconTile icon="users" size={34} />} title={<Link to={`/groups/${g.id}`} className="hover:underline">{names.group(g)}</Link>} sub={g.role ? t(`groups.memberRoles.${g.role}`) : t("groups.viaRule")} /></li>
                      ))}</ul>
                    )}
                  </Card>
                )}
                {access.roles && (
                  <Card title={t("rolesPage.title")}>
                    {access.roles.length === 0 ? <p className="text-small text-muted">{t("person.noRoles")}</p> : (
                      <ul className="flex flex-col gap-12">{access.roles.map((r) => (
                        <li key={r.id}><TwoLine lead={<IconTile icon="shield-check" size={34} />} title={<Link to={`/roles/${r.roleId}`} className="hover:underline">{names.role({ key: r.roleKey, name: r.roleName })}</Link>}
                          sub={[scope(r.departmentId), r.groupName && t("person.through", { name: r.groupName }), r.endsAt && t("rolesPage.until", { date: format.date(r.endsAt) })].filter(Boolean).join(" · ")} /></li>
                      ))}</ul>
                    )}
                  </Card>
                )}
                {access.apps && access.apps.length > 0 && (
                  <Card title={t("iapp.title")}>
                    <ul className="flex flex-col gap-12">{access.apps.map((a) => (
                      <li key={a.id} className="flex items-center justify-between gap-12">
                        <TwoLine lead={<IconTile icon={APP_ICON[a.id] ?? "app-window"} size={34} />} title={<Link to={`/apps/${a.id}/access`} className="hover:underline"><bdi>{appNames.app(a.id)}</bdi></Link>}
                          sub={[a.own ? t("iapp.byOwn") : a.allowed ? t("iapp.byGroup") : t("iapp.byNothing"), a.until && t("iapp.until", { date: format.date(a.until) }), a.state !== "on" && t(`iapp.state.${a.state}`)].filter(Boolean).join(" · ")} />
                        <Badge tone={a.allowed ? "ok" : a.own === "blocked" ? "bad" : "neutral"}>{t(a.allowed ? "iapp.full" : a.own === "blocked" ? "iapp.blocked" : "iapp.none_")}</Badge>
                      </li>
                    ))}</ul>
                  </Card>
                )}
              </div>
              {events && <Card title={t("person.recent")} action={events.length > 5 && <MoreLink to={`${base}/activity`}>{t("person.allActivity")}</MoreLink>}><Activity events={events.slice(0, 5)} /></Card>}
            </>
          )}
          {tab === "sessions" && sessions && <PersonSessions person={person} sessions={sessions} canChange={changeSignIn} />}
          {tab === "activity" && events && <Card title={t("person.activity")}><Activity events={events} /></Card>}
          {tab === "access" && <Permissions access={access} active={person.status === "active"} scope={scope} />}
        </div>
      </div>
      {open === "edit" && <PersonForm person={person} departments={departments} onClose={close} />}
      {open === "invite" && <InvitePerson person={person} onClose={close} />}
      {open === "password" && <ResetPassword person={person} onClose={close} />}
      {open === "twoStep" && signIn && <ManageTwoStep person={person} signIn={signIn} onClose={close} />}
      {open === "suspend" && <SuspendPerson person={person} onClose={close} />}
      {open === "delete" && <DeletePerson person={person} onClose={close} />}
    </>
  );
}

function Activity({ events }: { events: AuditEvent[] }) {
  const { t, format } = useI18n();
  const action = useActionName();
  if (events.length === 0) return <p className="text-small text-muted">{t("person.noActivity")}</p>;
  return (
    <ul className="flex flex-col gap-14">
      {events.map((e) => (
        <li key={e.id} className="flex items-center justify-between gap-12">
          <TwoLine lead={<IconTile icon={e.outcome === "ok" ? "activity" : "shield-alert"} tone={e.outcome === "ok" ? "lav" : "bad"} size={34} />} title={action(e.action)} sub={e.resourceName} />
          <time dateTime={e.at} className="shrink-0 text-small text-muted">{format.when(e.at)}</time>
        </li>
      ))}
    </ul>
  );
}

/** One row for each area and role, so it is clear which role to change. */
function Permissions({ access, active, scope }: { access: Access; active: boolean; scope: (department: string | null) => string }) {
  const { t, lang } = useI18n();
  const names = useNames();
  const rows = (access.roles ?? []).flatMap((role) => {
    const areas = [...new Set((access.permissions ?? []).filter((p) => p.roleId === role.roleId).map((p) => p.area))];
    return areas.map((area) => ({ role, area, given: access.permissions!.filter((p) => p.roleId === role.roleId && p.area === area) }));
  });
  if (rows.length === 0) return <Alert title={t("person.noPermissions")}>{t("person.noPermissionsHint")}</Alert>;
  return (
    <>
      {!active && <Alert tone="warn" title={t("person.inactive")} />}
      <Table label={t("person.access")} rows={rows} rowKey={(r) => `${r.role.id}.${r.area}`} empty={null} columns={[
        { key: "area", header: t("rolesPage.area"), cell: (r) => <span className="font-medium">{t(`areas.${r.area}`)}</span> },
        { key: "actions", header: t("person.permission"), cell: (r) => (["view", "change", "create", "delete"] as const).flatMap((a) => { const p = r.given.find((x) => x.action === a); return p ? [p.scope === "department" ? `${t(`actions.${a}`)} (${t("scope.own")})` : t(`actions.${a}`)] : []; }).join(lang === "ar" ? "، " : ", ") },
        { key: "by", header: t("person.grantedBy"), secondary: true, cell: (r) => <Link to={`/roles/${r.role.roleId}`} className="hover:underline"><bdi>{names.role({ key: r.role.roleKey, name: r.role.roleName })}</bdi></Link> },
        { key: "scope", header: t("rolesPage.appliesTo"), secondary: true, cell: (r) => <span className="text-muted">{scope(r.role.departmentId)}</span> },
      ]} />
      <Alert title={t("rolesPage.neverPrivate")} />
    </>
  );
}
