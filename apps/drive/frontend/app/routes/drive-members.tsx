import { useState } from "react";
import { useLoaderData, useRevalidator, useRouteError, useRouteLoaderData, type ClientLoaderFunctionArgs } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Badge, Button, Dialog, Field, Select, Table, TwoLine, useToast } from "@riwaq/ui";
import { Problem } from "../components/problem";
import { PeoplePicker, Who, useFail, useSub } from "../components/share";
import { api, GIVEN, type Drive, type Found, type Member, type Role } from "../lib/api";
import { useMe } from "../lib/place";
import { manages } from "./drive";

export async function clientLoader({ params }: ClientLoaderFunctionArgs) {
  return (await api.get<{ items: Member[] }>(`/drives/${params.id}/members`)).items;
}

const TONE = { manager: "dark", editor: "info", contributor: "info", viewer: "neutral", owner: "dark", none: "neutral" } as const;

/** Who belongs to a Shared Drive and what they may do. Those who manage it change that. */
export default function DriveMembers() {
  const { t, format } = useI18n();
  const me = useMe();
  const toast = useToast();
  const fail = useFail();
  const sub = useSub();
  const { revalidate } = useRevalidator();
  const d = useRouteLoaderData("routes/drive") as Drive;
  const members = useLoaderData<typeof clientLoader>();
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<Member | null>(null);
  const can = manages(d);
  const set = async (who: { kind: string; id: string }[], role: Role | "none") => {
    try {
      await api.put(`/drives/${d.id}/members`, { who: who.map(({ kind, id }) => ({ kind, id })), role });
      toast({ text: role === "none" ? t("drives.memberRemoved") : t("share.changed") });
      revalidate();
      return true;
    } catch (err) { fail(err); return false; }
  };
  return (
    <>
      {can && <div className="mb-16 flex justify-end"><Button icon="user-plus" onClick={() => setAdding(true)}>{t("drives.addMembers")}</Button></div>}
      <Table label={t("drives.members")} rows={members} rowKey={(m) => `${m.kind}${m.id}`}
        columns={[
          { key: "who", header: t("drives.member"), cell: (m) => <TwoLine lead={<Who g={m} />} title={m.id === me.id ? t("share.you", { name: m.name }) : m.name || t("share.unknown")} sub={sub(m)} /> },
          { key: "role", header: t("drives.can"), cell: (m) => can
            ? <label className="block w-170"><span className="sr-only">{t("share.roleFor", { name: m.name })}</span><Select value={m.role} onChange={(e) => void set([m], e.target.value as Role)} options={GIVEN.map((r) => ({ value: r, label: t(`drives.role.${r}`) }))} /></label>
            : <Badge tone={TONE[m.role]}>{t(`drives.role.${m.role}`)}</Badge> },
          { key: "added", header: t("drives.added"), cell: (m) => <span className="text-small text-muted">{format.date(m.addedAt)}</span> },
          ...(can ? [{ key: "remove", header: <span className="sr-only">{t("share.remove")}</span>, cell: (m: Member) => <Button kind="ghost" onClick={() => setRemoving(m)}>{t("share.remove")}</Button> }] : []),
        ]} />
      {adding && <AddMembers d={d} onClose={() => setAdding(false)} onAdd={async (who, role) => { if (await set(who, role)) setAdding(false); }} />}
      {removing && (
        <Dialog tone="bad" icon="user-x" width={440} title={t("drives.removeTitle", { name: removing.name || t("share.unknown"), drive: d.name })} description={t("drives.removeHint")}
          onClose={() => setRemoving(null)} onSubmit={async () => { await set([removing], "none"); setRemoving(null); }}
          footer={<><Button kind="secondary" onClick={() => setRemoving(null)}>{t("dialogs.cancel")}</Button><Button type="submit" kind="danger">{t("share.remove")}</Button></>} />
      )}
    </>
  );
}

function AddMembers({ d, onClose, onAdd }: { d: Drive; onClose: () => void; onAdd: (who: Found[], role: Role) => void }) {
  const { t } = useI18n();
  const [chosen, setChosen] = useState<Found[]>([]);
  const [role, setRole] = useState<Role>("contributor");
  return (
    <Dialog width={560} title={t("drives.addTo", { name: d.name })} onClose={onClose} onSubmit={() => onAdd(chosen, role)}
      footer={<><Button kind="secondary" onClick={onClose}>{t("dialogs.cancel")}</Button><Button type="submit" icon="user-plus" disabled={!chosen.length}>{t("drives.add")}</Button></>}>
      <PeoplePicker chosen={chosen} onChange={setChosen} />
      <Field label={t("share.role")}><Select value={role} onChange={(e) => setRole(e.target.value as Role)} options={GIVEN.map((r) => ({ value: r, label: t(`drives.role.${r}`) }))} /></Field>
      <p className="text-caption text-muted">{t(`drives.roleHint.${role}`)}</p>
    </Dialog>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
