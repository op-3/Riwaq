import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Card, Dialog, Field, Menu, Select, SettingRow, Switch, Table, TextArea, TextInput } from "@riwaq/ui";
import { MeetProblem, MeetTop, Radios, serverName, useMayMeet } from "../components/meet-parts";
import { api } from "../lib/api";
import { fromMeet, type Balancing, type Server, type ServerGroup } from "../lib/meet";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/meet-balancing";

export function clientLoader({ request: { signal } }: Route.ClientLoaderArgs) {
  return fromMeet(async () => {
    const [balancing, servers] = await Promise.all([api.get<Balancing>("/meet/balancing", undefined, signal), api.get<{ items: Server[] }>("/meet/servers", undefined, signal)]);
    return { ...balancing, servers: servers.items };
  });
}

export default function MeetBalancing({ loaderData: { data, problem } }: Route.ComponentProps) {
  const { t } = useI18n();
  const may = useMayMeet();
  const save = useAction(), remove = useAction("inline");
  const [edit, setEdit] = useState<ServerGroup | "new" | null>(null), [gone, setGone] = useState<ServerGroup | null>(null);
  const top = (<><title>{`${t("meet.balancing")} · Riwaq Admin`}</title><MeetTop title={t("meet.balancing")} parent={{ to: "/meet/servers", label: t("meet.tabs.servers") }} /></>);
  if (!data) return (<>{top}<MeetProblem problem={problem} /></>);
  const { how, groups, servers } = data;
  return (
    <>
      {top}
      <div className="flex flex-col gap-16">
        <Card>
          <SettingRow title={t("meet.b.how")} hint={t("meet.b.howHint")}>
            <Radios label={t("meet.b.how")} disabled={!may("change") || save.busy} value={how} onChange={(v) => void save.run(() => api.put("/meet/balancing", { how: v }), t("meet.b.saved"))}
              options={(["closest", "least", "fixed"] as const).map((v) => ({ value: v, label: t(`meet.b.${v}`), hint: t(`meet.b.${v}Hint`) }))} />
          </SettingRow>
        </Card>
        <Card title={t("meet.b.groups")} action={may("create") && <Button kind="secondary" icon="plus" onClick={() => setEdit("new")}>{t("meet.b.add")}</Button>}>
          <Table flat label={t("meet.b.groups")} rows={groups} rowKey={(g) => g.id} empty={<p className="py-8 text-small text-muted">{t("meet.b.none")}</p>} columns={[
            { key: "name", header: t("meet.group"), cell: (g) => <span className="font-medium"><bdi>{g.name}</bdi></span> },
            { key: "nets", header: t("meet.b.networks"), cell: (g) => <span>{g.networks.length > 0 && <bdi dir="ltr">{g.networks.join(", ")}</bdi>}{g.others && <span className="block text-caption text-muted">{t("meet.b.others")}</span>}{!g.others && g.networks.length === 0 && "–"}</span> },
            { key: "servers", header: t("meet.tabs.servers"), secondary: true, cell: (g) => <bdi>{servers.filter((s) => s.group === g.name).map((s) => serverName(servers, s.id, t("meet.builtinServer"))).join(", ") || t("meet.b.noServers")}</bdi> },
            { key: "full", header: t("meet.b.ifFull"), secondary: true, cell: (g) => <bdi>{groups.find((x) => x.id === g.fallback)?.name ?? t("meet.b.any")}</bdi> },
            { key: "do", header: <span className="sr-only">{t("meet.actions")}</span>, className: "w-60", cell: (g) => (may("change") || may("delete")) && <Menu label={t("meet.actions")} items={[...(may("change") ? [{ label: t("meet.edit"), icon: "pencil" as const, onSelect: () => setEdit(g) }] : []), ...(may("delete") ? [{ label: t("meet.remove"), icon: "trash-2" as const, danger: true, onSelect: () => setGone(g) }] : [])]} /> },
          ]} />
        </Card>
      </div>
      {edit && <EditGroup group={edit === "new" ? null : edit} groups={groups} onClose={() => setEdit(null)} />}
      {gone && (
        <Dialog icon="trash-2" tone="bad" width={440} title={t("meet.b.removeTitle", { name: gone.name })} description={t("meet.b.removeHint")} onClose={() => setGone(null)} onSubmit={() => void remove.run(() => api.delete(`/meet/groups/${gone.id}`), t("meet.removed")).then((ok) => ok && setGone(null))}
          footer={<><Button kind="ghost" onClick={() => setGone(null)}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={remove.busy}>{t("meet.remove")}</Button></>}>{remove.failure}</Dialog>
      )}
    </>
  );
}

function EditGroup({ group, groups, onClose }: { group: ServerGroup | null; groups: ServerGroup[]; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [name, setName] = useState(group?.name ?? ""), [networks, setNetworks] = useState((group?.networks ?? []).join("\n")), [fallback, setFallback] = useState(group?.fallback ?? ""), [others, setOthers] = useState(group?.others ?? groups.length === 0);
  const save = () => void run(() => {
    const body = { name, networks: networks.split(/[\s,]+/).filter(Boolean), fallback: fallback || null, others };
    return group ? api.put(`/meet/groups/${group.id}`, body) : api.post("/meet/groups", body);
  }, t("meet.b.saved")).then((ok) => ok && onClose());
  return (
    <Dialog icon="network" title={t(group ? "meet.b.editTitle" : "meet.b.addTitle")} description={t("meet.b.addHint")} onClose={onClose} onSubmit={save} footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("meet.save")}</Button></>}>
      {failure}
      <Field label={t("meet.name")} error={fieldError("name") && t("meet.errors.name")}><TextInput autoFocus maxLength={60} value={name} onChange={(e) => { touch("name"); setName(e.target.value); }} /></Field>
      <Field label={t("meet.b.networks")} hint={t("meet.b.networksHint")} error={fieldError("networks") && t("meet.b.badNetworks")}><TextArea dir="ltr" rows={3} placeholder="10.10.0.0/16" value={networks} onChange={(e) => { touch("networks"); setNetworks(e.target.value); }} /></Field>
      <Field label={t("meet.b.ifFull")}><Select value={fallback} onChange={(e) => setFallback(e.target.value)} options={[{ value: "", label: t("meet.b.any") }, ...groups.filter((g) => g.id !== group?.id).map((g) => ({ value: g.id, label: g.name }))]} /></Field>
      <SettingRow title={t("meet.b.othersTitle")} hint={t("meet.b.othersHint")}><Switch label={t("meet.b.othersTitle")} checked={others} onChange={setOthers} /></SettingRow>
    </Dialog>
  );
}
