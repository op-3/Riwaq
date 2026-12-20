import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, Card, Dialog } from "@riwaq/ui";
import { api, type Reconciliation, type UnknownAccount } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";

/** How Riwaq's records and the sign-in service's accounts compare, and the accounts that belong to nobody. */
export function ReconciliationCard({ last }: { last: Reconciliation | null }) {
  const { t, format } = useI18n();
  const change = useCan()("signin", "change");
  const { busy, run } = useAction();
  const [removing, setRemoving] = useState<UnknownAccount | null>(null);
  const repaired = last ? last.missing + last.wrongState + last.wrongDetails : 0;
  const name = (u: UnknownAccount) => u.email || u.username;
  return (
    <Card title={t("signIn.match.title")} action={change && <Button kind="secondary" icon="refresh-cw" loading={busy} onClick={() => void run(() => api.post("/sign-in/reconciliation", {}), t("signIn.match.compared"))}>{t("signIn.match.now")}</Button>}>
      {!last ? <p className="text-small text-muted">{t("signIn.match.never")}</p> : (
        <div className="flex flex-col gap-14">
          <p className="text-small text-muted">{t("signIn.match.last", { when: format.when(new Date(last.at)), count: last.people })}</p>
          {repaired === 0
            ? <Alert tone="ok" title={t("signIn.match.same")} />
            : <Alert tone="warn" title={t("signIn.match.repaired", { count: repaired })}>
                {[last.missing > 0 && t("signIn.match.missing", { count: last.missing }), last.wrongState > 0 && t("signIn.match.wrongState", { count: last.wrongState }), last.wrongDetails > 0 && t("signIn.match.wrongDetails", { count: last.wrongDetails })].filter(Boolean).join(" ")}
              </Alert>}
          {last.waiting > 0 && <p className="text-small text-muted">{t("signIn.match.waiting", { count: last.waiting })}</p>}
          {last.unknownTotal > 0 && (
            <section aria-label={t("signIn.match.unknownTitle", { count: last.unknownTotal })}>
              <h3 className="text-small font-medium">{t("signIn.match.unknownTitle", { count: last.unknownTotal })}</h3>
              <p className="mt-4 text-small text-muted">{t("signIn.match.unknownHint")}</p>
              <ul className="mt-10 divide-y divide-line">
                {last.unknown.map((u) => (
                  <li key={u.id} className="flex flex-wrap items-center gap-x-12 gap-y-8 py-10 text-small">
                    <bdi className="min-w-0 flex-1 truncate font-medium">{name(u)}</bdi>
                    {u.directory ? <Badge tone="info">{t("signIn.match.fromDirectory")}</Badge> : <Badge tone={u.enabled ? "warn" : "neutral"}>{t(u.enabled ? "signIn.match.canSignIn" : "signIn.match.off")}</Badge>}
                    {change && !u.directory && <span className="flex gap-6">
                      {u.enabled && <Button kind="secondary" disabled={busy} onClick={() => void run(() => api.post(`/sign-in/reconciliation/accounts/${u.id}/disable`, {}), t("signIn.match.switchedOff", { name: name(u) }))}>{t("signIn.match.switchOff")}<span className="sr-only"> {name(u)}</span></Button>}
                      <Button kind="ghost" disabled={busy} onClick={() => setRemoving(u)}>{t("signIn.match.remove")}<span className="sr-only"> {name(u)}</span></Button>
                    </span>}
                  </li>
                ))}
              </ul>
              {last.unknownTotal > last.unknown.length && <p className="mt-8 text-small text-muted">{t("signIn.match.more", { count: last.unknownTotal - last.unknown.length })}</p>}
            </section>
          )}
        </div>
      )}
      {removing && <RemoveAccount account={removing} name={name(removing)} onClose={() => setRemoving(null)} />}
    </Card>
  );
}

function RemoveAccount({ account, name, onClose }: { account: UnknownAccount; name: string; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const submit = async () => { if (await run(() => api.post(`/sign-in/reconciliation/accounts/${account.id}/remove`, {}), t("signIn.match.removed", { name }))) onClose(); };
  return (
    <Dialog icon="trash-2" tone="bad" title={t("signIn.match.removeTitle", { name })} description={t("signIn.match.removeHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("signIn.match.remove")}</Button></>}>
      {failure}
    </Dialog>
  );
}
