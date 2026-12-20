import { useState } from "react";
import { Link, useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Card, Dialog, Field, TextArea } from "@riwaq/ui";
import { AuthorityDetails, ExpiryBadge, daysLeft, shortName, type Authority } from "../components/authority";
import { requestKey, useWhole } from "../components/monitoring-parts";
import { SecurityTop } from "../components/security-parts";
import { api, type Authorities, type Operation } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/security-authorities";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return api.get<Authorities>("/security/authorities", undefined, request.signal);
}

export default function SecurityAuthorities({ loaderData: v }: Route.ComponentProps) {
  const { t } = useI18n();
  const may = useCan()("security", "change");
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<Authority | null>(null);
  const ready = v.managed && v.agent.state === "connected" && !v.running;
  const soon = v.authorities.filter((a) => { const l = daysLeft(a); return l.soon && !l.expired; });
  const expired = v.authorities.filter((a) => daysLeft(a).expired);

  return (
    <>
      <title>{`${t("authorities.title")} · Riwaq Admin`}</title>
      <SecurityTop actions={may && ready && <Button icon="plus" onClick={() => setAdding(true)}>{t("authorities.add")}</Button>} />
      <div className="flex flex-col gap-16">
        {!v.managed && <Alert tone="info" title={t("authorities.notManaged")} />}
        {v.managed && v.agent.state !== "connected" && <Alert tone="warn" title={t("authorities.agentDown")} />}
        {v.running && <Alert tone="info" title={t("authorities.applying")} action={<Link className="text-small font-medium text-violet" to={`/monitoring/agent/operations/${v.running.id}`}>{t("authorities.follow")}</Link>} />}
        {expired.map((a) => <Alert key={a.fingerprint} tone="bad" title={t("authorities.expiredOne", { name: shortName(a.subject) })} />)}
        {soon.length > 0 && <Alert tone="warn" title={t("authorities.expiring", { count: soon.length })} />}
        <Card title={t("authorities.trusted")}>
          <p className="mb-14 text-small text-muted">{t("authorities.about")}</p>
          {v.authorities.length === 0 ? <p className="text-small text-muted">{t("authorities.none")}</p> : (
            <ul>{v.authorities.map((a) => (
              <li key={a.fingerprint} className="flex flex-col gap-12 border-t border-line py-16 first:border-t-0 first:pt-0 last:pb-0">
                <div className="flex items-center justify-between gap-12">
                  <span className="flex min-w-0 items-center gap-8"><span className="truncate font-medium"><bdi>{shortName(a.subject)}</bdi></span><ExpiryBadge authority={a} /></span>
                  {may && ready && <Button kind="ghost" onClick={() => setRemoving(a)}>{t("authorities.remove")}</Button>}
                </div>
                <AuthorityDetails authority={a} />
              </li>
            ))}</ul>
          )}
        </Card>
      </div>
      {adding && <Add onClose={() => setAdding(false)} />}
      {removing && <Remove authority={removing} onClose={() => setRemoving(null)} />}
    </>
  );
}

/** After the Agent was asked: its operation page shows the progress to whoever may see the Agent. */
function useFollow() {
  const navigate = useNavigate();
  const whole = useWhole();
  return (op: Operation) => { if (whole("agent")) void navigate(`/monitoring/agent/operations/${op.id}`); };
}

function Add({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const follow = useFollow();
  const check = useAction("inline");
  const save = useAction("inline");
  const [pem, setPem] = useState("");
  const [seen, setSeen] = useState<Authority[] | null>(null);
  const [key] = useState(requestKey);
  const inspect = () => check.run(async () => setSeen((await api.post<{ items: Authority[] }>("/security/authorities/inspect", { pem })).items), "");
  const submit = async () => {
    if (!seen) return inspect();
    let op: Operation | undefined;
    if (await save.run(async () => { op = await api.post<Operation>("/security/authorities", { pem, key }); }, t("authorities.asked")) && op) {
      onClose();
      follow(op);
    }
  };
  const file = async (f: File | undefined) => { if (f && f.size <= 64 * 1024) { setPem(await f.text()); setSeen(null); } };
  return (
    <Dialog icon="shield-check" width={560} title={t("authorities.add")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button>
        {seen ? <Button type="submit" loading={save.busy}>{t("authorities.trust")}</Button> : <Button type="submit" disabled={!pem.trim()} loading={check.busy}>{t("authorities.check")}</Button>}</>}>
      {check.failure}{save.failure}
      {!seen ? (
        <div className="flex flex-col gap-12">
          <Field label={t("authorities.paste")} hint={t("authorities.pasteHint")} error={check.fieldError("pem")}>
            <TextArea dir="ltr" rows={8} className="font-mono text-caption" value={pem} onChange={(e) => setPem(e.target.value)} />
          </Field>
          <label className="text-small text-muted">{t("authorities.file")} <input type="file" accept=".pem,.crt,.cer" className="ms-8 text-small" onChange={(e) => void file(e.target.files?.[0])} /></label>
        </div>
      ) : (
        <div className="flex flex-col gap-16">
          <p className="text-small font-medium">{t("authorities.review")}</p>
          {seen.map((a) => <div key={a.fingerprint} className="rounded-md border border-line p-12"><AuthorityDetails authority={a} /></div>)}
          <Alert tone="info" title={t("authorities.restart")} />
        </div>
      )}
    </Dialog>
  );
}

function Remove({ authority, onClose }: { authority: Authority; onClose: () => void }) {
  const { t } = useI18n();
  const follow = useFollow();
  const { busy, run, failure } = useAction("inline");
  const [key] = useState(requestKey);
  const submit = async () => {
    let op: Operation | undefined;
    if (await run(async () => { op = await api.post<Operation>(`/security/authorities/${authority.fingerprint}/remove`, { key }); }, t("authorities.asked")) && op) {
      onClose();
      follow(op);
    }
  };
  return (
    <Dialog icon="trash-2" tone="warn" title={t("authorities.removeAsk", { name: shortName(authority.subject) })} description={t("authorities.removeHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" kind="danger" loading={busy}>{t("authorities.remove")}</Button></>}>
      {failure}
      <Alert tone="info" title={t("authorities.restart")} />
    </Dialog>
  );
}
