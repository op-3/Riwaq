import { useEffect, useState } from "react";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Avatar, Badge, Button, Card, Dialog, Field, IconButton, IconTile, Segmented, Select, Switch, Table, TextInput, TwoLine } from "@riwaq/ui";
import { AppHead, useAppNames } from "../components/apps-parts";
import { Picker, useNames, type Pick } from "../components/people-parts";
import { api, type AppDetails, type GroupRow } from "../lib/api";
import { fullName } from "../lib/full-name";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/app-access";

export const clientLoader = ({ params, request }: Route.ClientLoaderArgs) => api.get<AppDetails>(`/apps/${params.id}`, undefined, request.signal);

type GroupAccess = AppDetails["groups"][number];
type PersonAccess = AppDetails["persons"][number];

/** The end of the chosen day, where the administrator is. */
const endOf = (day: string) => { const [y, m, d] = day.split("-").map(Number); return new Date(y!, m! - 1, d!, 23, 59, 59).toISOString(); };

export default function AppAccess({ loaderData: app }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useNames(), name = useAppNames().app(app.id);
  const editable = useMe().permissions.apps?.change === "all";
  const { busy, run } = useAction();
  const [adding, setAdding] = useState<"" | "group" | "person">("");
  const level = (allow: boolean, blocked: string) => <Badge tone={allow ? "ok" : blocked === "blocked" ? "bad" : "neutral"}>{t(allow ? "iapp.full" : `iapp.${blocked}`)}</Badge>;
  const setGroup = (g: GroupAccess, allow: boolean) => run(() => api.put(`/apps/${app.id}/groups/${g.id}`, { allow }), t("people.saved"));
  const setPerson = (p: PersonAccess, allow: boolean) => run(() => api.put(`/apps/${app.id}/people/${p.id}`, { allow, until: allow && !p.expired ? p.until : null }), t("people.saved"));
  const personNote = (p: PersonAccess) => [p.status === "suspended" && t("people.statuses.suspended"), p.until && t(p.expired ? "iapp.ended" : "iapp.until", { date: format.date(p.until) })].filter(Boolean).join(" · ") || (fullName(p) === p.email ? undefined : p.email);
  return (
    <>
      <AppHead app={app} />
      <div className="grid grid-cols-1 items-start gap-16 lg:grid-cols-2">
        <Card title={t("groups.title")} action={editable && <Button kind="secondary" icon="plus" onClick={() => setAdding("group")}>{t("iapp.addGroup")}</Button>}>
          <Table flat label={t("groups.title")} rows={app.groups} rowKey={(g) => g.id} empty={<p className="py-16 text-small text-muted">{t("iapp.noGroups", { name })}</p>}
            columns={[
              { key: "group", header: t("iapp.group"), className: "max-md:w-full max-md:max-w-0", cell: (g) => <TwoLine lead={<IconTile icon="users" size={34} />} title={<bdi>{names.group(g)}</bdi>} /> },
              { key: "people", header: t("people.title"), secondary: true, cell: (g) => format.number(g.people) },
              { key: "access", header: t("iapp.access"), secondary: true, cell: (g) => level(g.allow, "none_") },
              { key: "set", header: <span className="sr-only">{t("iapp.change")}</span>, className: "w-100", cell: (g) => editable && (
                <span className="flex items-center justify-end gap-8">
                  <Switch label={t("iapp.allowFor", { name: names.group(g) })} checked={g.allow} disabled={busy} onChange={(v) => void setGroup(g, v)} />
                  <IconButton kind="outline" icon="x" size={30} label={t("iapp.removeFor", { name: names.group(g) })} onClick={() => void run(() => api.delete(`/apps/${app.id}/groups/${g.id}`), t("iapp.removed"))} />
                </span>) },
            ]} />
        </Card>
        <Card title={t("iapp.ownSetting")} action={editable && <Button kind="secondary" icon="plus" onClick={() => setAdding("person")}>{t("iapp.addPerson")}</Button>}>
          <Table flat label={t("iapp.ownSetting")} rows={app.persons} rowKey={(p) => p.id} empty={<p className="py-16 text-small text-muted">{t("iapp.noPersons")}</p>}
            columns={[
              { key: "person", header: t("iapp.person"), className: "max-md:w-full max-md:max-w-0", cell: (p) => <TwoLine lead={<Avatar name={fullName(p)} size={34} />} title={<bdi>{fullName(p)}</bdi>} sub={personNote(p)} /> },
              { key: "access", header: t("iapp.access"), secondary: true, cell: (p) => (p.expired ? <Badge tone="neutral">{t("iapp.ended")}</Badge> : level(p.allow, "blocked")) },
              { key: "set", header: <span className="sr-only">{t("iapp.change")}</span>, className: "w-100", cell: (p) => editable && (
                <span className="flex items-center justify-end gap-8">
                  <Switch label={t("iapp.allowFor", { name: fullName(p) })} checked={p.allow && !p.expired} disabled={busy} onChange={(v) => void setPerson(p, v)} />
                  <IconButton kind="outline" icon="x" size={30} label={t("iapp.removeFor", { name: fullName(p) })} onClick={() => void run(() => api.delete(`/apps/${app.id}/people/${p.id}`), t("iapp.removed"))} />
                </span>) },
            ]} />
        </Card>
      </div>
      <div className="mt-16">
        <Alert tone="info" title={t("iapp.personalWins")}>
          {t(app.state === "on" ? "iapp.canOpen" : "iapp.couldOpen", { count: app.people ?? 0, name })} {t("iapp.groupOffNote")}
        </Alert>
      </div>
      {adding === "group" && <AddGroup app={app} onClose={() => setAdding("")} />}
      {adding === "person" && <AddPerson app={app} onClose={() => setAdding("")} />}
    </>
  );
}

function AddGroup({ app, onClose }: { app: AppDetails; onClose: () => void }) {
  const { t } = useI18n();
  const names = useNames();
  const { busy, run, failure } = useAction("inline");
  const [groups, setGroups] = useState<GroupRow[] | null>(null);
  const [group, setGroup] = useState("");
  // Every group can be chosen, so every page of the list is read when the dialog opens.
  useEffect(() => {
    const stop = new AbortController();
    void (async () => {
      const all: GroupRow[] = [];
      try {
        for (let page = 1; ; page++) {
          const got = await api.get<Page<GroupRow>>("/groups", { page, pageSize: 100 }, stop.signal);
          all.push(...got.items);
          if (got.items.length < 100 || all.length >= got.total) break;
        }
      } catch { /* what was read so far is offered */ }
      if (!stop.signal.aborted) setGroups(all.filter((g) => !app.groups.some((x) => x.id === g.id)));
    })();
    return () => stop.abort();
  }, [app.groups]);
  const submit = async () => { if (group && await run(() => api.put(`/apps/${app.id}/groups/${group}`, { allow: true }), t("people.saved"))) onClose(); };
  return (
    <Dialog title={t("iapp.addGroup")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy} disabled={!group}>{t("iapp.addGroup")}</Button></>}>
      {failure}
      <Field label={t("iapp.group")} hint={t("iapp.addGroupHint")}>
        <Select value={group} disabled={!groups} onChange={(e) => setGroup(e.target.value)} options={[{ value: "", label: t(groups ? "iapp.chooseGroup" : "iapp.loading") }, ...(groups ?? []).map((g) => ({ value: g.id, label: names.group(g) }))]} />
      </Field>
    </Dialog>
  );
}

function AddPerson({ app, onClose }: { app: AppDetails; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, fieldError, failure } = useAction("inline");
  const [picked, setPicked] = useState<Pick[]>([]);
  const [allow, setAllow] = useState<"full" | "blocked">("full");
  const [day, setDay] = useState("");
  const submit = async () => {
    const person = picked[0];
    if (person && await run(() => api.put(`/apps/${app.id}/people/${person.id}`, { allow: allow === "full", until: allow === "full" && day ? endOf(day) : null }), t("people.saved"))) onClose();
  };
  return (
    <Dialog title={t("iapp.addPerson")} width={520} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy} disabled={picked.length === 0}>{t("iapp.addPerson")}</Button></>}>
      {failure}
      <Picker picked={picked} onChange={setPicked} exclude={app.persons.map((p) => p.id)} />
      <div><Segmented label={t("iapp.access")} value={allow} onChange={setAllow} options={[{ value: "full", label: t("iapp.full") }, { value: "blocked", label: t("iapp.blocked") }]} /></div>
      {allow === "full" && (
        <Field label={t("iapp.untilLabel")} hint={t("iapp.untilHint")} error={fieldError("until")}>
          <TextInput type="date" value={day} onChange={(e) => setDay(e.target.value)} />
        </Field>
      )}
    </Dialog>
  );
}
