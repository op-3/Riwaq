import { useEffect, useState } from "react";
import type { Page } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Dialog, Field, Select, TextInput } from "@riwaq/ui";
import { api, type GroupRow, type PersonRow } from "../lib/api";
import { fullName } from "../lib/full-name";
import { useAction } from "../lib/use-action";

export type BulkResult = { done: number; failed: { id: string; code: string }[] };
const REASONS = ["wrong_state", "yourself", "not_found", "left_directory", "last_super_admin"];

/** Suspends the chosen accounts. Each one is decided on its own, so the dialog says which were left as they were. */
export function BulkSuspend({ people, onClose }: { people: PersonRow[]; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [reason, setReason] = useState("");
  const [result, setResult] = useState<BulkResult | null>(null);
  const submit = async () => {
    let got: BulkResult | undefined;
    const ok = await run(async () => (got = await api.post<BulkResult>("/people/bulk/suspend", { ids: people.map((p) => p.id), reason })),
      (r) => (r.failed.length ? "" : t("people.bulk.suspended", { count: r.done })));
    if (ok && got?.failed.length) setResult(got);
    else if (ok) onClose();
  };
  if (result) {
    const name = (id: string) => { const p = people.find((x) => x.id === id); return p ? fullName(p) || p.email : id; };
    return (
      <Dialog icon="user-x" tone="warn" title={t("people.bulk.notChanged", { count: result.failed.length })} onClose={onClose}
        footer={<Button onClick={onClose}>{t("people.bulk.done")}</Button>}>
        {result.done > 0 && <Alert tone="ok" title={t("people.bulk.suspended", { count: result.done })} />}
        <ul className="flex flex-col gap-10">
          {result.failed.map((f) => (
            <li key={f.id} className="flex flex-wrap items-baseline justify-between gap-x-12 text-small">
              <bdi className="font-medium">{name(f.id)}</bdi>
              <span className="text-muted">{t(`people.bulk.reasons.${REASONS.includes(f.code) ? f.code : "other"}`)}</span>
            </li>
          ))}
        </ul>
      </Dialog>
    );
  }
  return (
    <Dialog icon="user-x" tone="warn" title={t("people.bulk.suspendTitle", { count: people.length })} description={t("people.bulk.suspendHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("people.bulk.suspend")}</Button></>}>
      {failure}
      {fieldError("ids") && <p role="alert" className="text-small text-bad">{fieldError("ids")}</p>}
      <Field label={t("people.reason")} error={fieldError("reason")}><TextInput value={reason} onChange={(e) => { touch("reason"); setReason(e.target.value); }} maxLength={300} autoFocus /></Field>
    </Dialog>
  );
}

/** Adds the chosen people to one group. The server adds all of them or none. */
export function BulkGroup({ people, onClose }: { people: PersonRow[]; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, fieldError, failure } = useAction("inline");
  const [groups, setGroups] = useState<Page<GroupRow> | null>(null);
  const [unreachable, setUnreachable] = useState(false);
  const [group, setGroup] = useState("");
  useEffect(() => {
    const stop = new AbortController();
    api.get<Page<GroupRow>>("/groups", { kind: "manual", pageSize: 100 }, stop.signal)
      .then((g) => { setGroups(g); setGroup(g.items[0]?.id ?? ""); })
      .catch(() => { if (!stop.signal.aborted) setUnreachable(true); });
    return () => stop.abort();
  }, []);
  const submit = async () => {
    if (group && await run(() => api.post(`/groups/${group}/members`, { users: people.map((p) => p.id), role: "member" }), t("groups.membersAdded", { count: people.length }))) onClose();
  };
  return (
    <Dialog icon="users" title={t("people.bulk.groupTitle", { count: people.length })} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy} disabled={!group}>{t("people.bulk.addToGroup")}</Button></>}>
      {failure}
      {unreachable && <Alert tone="bad" title={t("state.errorHint")} />}
      {fieldError("users") && <p role="alert" className="text-small text-bad">{fieldError("users")}</p>}
      {groups && groups.items.length === 0 && <p className="text-small text-muted">{t("people.bulk.noGroups")}</p>}
      {groups && groups.items.length > 0 && (
        <Field label={t("people.bulk.group")} hint={groups.total > groups.items.length ? t("people.bulk.firstGroups") : undefined}>
          <Select value={group} onChange={(e) => setGroup(e.target.value)} options={groups.items.map((g) => ({ value: g.id, label: g.name }))} />
        </Field>
      )}
    </Dialog>
  );
}
