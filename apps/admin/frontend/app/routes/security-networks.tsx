import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Card, Dialog, Field, Segmented, Switch, TextInput } from "@riwaq/ui";
import { SecurityTop } from "../components/security-parts";
import { api, type Network, type Networks } from "../lib/api";
import { useCan } from "../lib/me";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/security-networks";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return api.get<Networks>("/security/networks", undefined, request.signal);
}

/** One address is shown without its /32 or /128. */
const shown = (cidr: string) => cidr.replace(/\/(32|128)$/, (m) => ((m === "/32") === !cidr.includes(":") ? "" : m));

export default function SecurityNetworks({ loaderData: n }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const may = useCan()("security", "change");
  const { busy, run } = useAction();
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<Network | null>(null);
  const yours = n.trusted.find((x) => x.id === n.yourNetwork);
  const toggle = (x: Network, enabled: boolean) => run(() => api.put(`/security/networks/${x.id}`, { enabled }), t(enabled ? "networks.switchedOn" : "networks.switchedOff", { name: x.name }));
  const row = "flex items-center justify-between gap-12 border-t border-line py-14 first:border-t-0 first:pt-0 last:pb-0";

  return (
    <>
      <title>{`${t("networks.title")} · Riwaq Admin`}</title>
      <SecurityTop actions={may && <Button icon="plus" onClick={() => setAdding(true)}>{t("networks.add")}</Button>} />
      <div className="grid items-start gap-16 lg:grid-cols-2">
        <Card title={t("networks.trusted")}>
          <p className="mb-14 text-small text-muted">{t(n.required ? "networks.trustedAbout" : "networks.trustedUnused")}</p>
          {n.trusted.length === 0 ? <p className="text-small text-muted">{t("networks.noTrusted")}</p> : (
            <ul>{n.trusted.map((x) => (
              <li key={x.id} className={row}>
                <span className="min-w-0"><span className="block truncate font-medium"><bdi>{x.name}</bdi></span><span dir="ltr" className="block text-small text-muted">{shown(x.cidr)}</span></span>
                <span className="flex shrink-0 items-center gap-12">
                  {may && <Button kind="ghost" onClick={() => setRemoving(x)}>{t("networks.remove")}</Button>}
                  <Switch checked={x.enabled} disabled={!may || busy} onChange={(v) => toggle(x, v)} label={t("networks.use", { name: x.name })} />
                </span>
              </li>
            ))}</ul>
          )}
        </Card>
        <Card title={t("networks.blocked")}>
          <p className="mb-14 text-small text-muted">{t("networks.blockedAbout")}</p>
          {n.blocked.length === 0 ? <p className="text-small text-muted">{t("networks.noBlocked")}</p> : (
            <ul>{n.blocked.map((x) => (
              <li key={x.id} className={row}>
                <span className="min-w-0"><span dir="ltr" className="block font-medium [html[dir=rtl]_&]:text-right">{shown(x.cidr)}</span>
                  <span className="block truncate text-small text-muted"><bdi>{[x.name, t("networks.added", { date: format.date(x.addedAt), name: x.addedBy || "Riwaq" })].filter(Boolean).join(" · ")}</bdi></span></span>
                {may && <Button kind="ghost" onClick={() => setRemoving(x)}>{t("networks.remove")}</Button>}
              </li>
            ))}</ul>
          )}
        </Card>
      </div>
      <div className="mt-16">
        {yours && n.required
          ? <Alert tone="warn" title={t("networks.youAreOn", { name: yours.name })}>{t("networks.youAreOnAbout")}</Alert>
          : <Alert tone="info" title={t("networks.yourAddress", { address: n.yourAddress })}>{yours ? t("networks.inside", { name: yours.name }) : t("networks.outside")}</Alert>}
      </div>
      {adding && <Add onClose={() => setAdding(false)} />}
      {removing && <Remove network={removing} onClose={() => setRemoving(null)} />}
    </>
  );
}

function Add({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure, fieldError, touch } = useAction("inline");
  const [kind, setKind] = useState<Network["kind"]>("trusted");
  const [name, setName] = useState("");
  const [cidr, setCidr] = useState("");
  const submit = async () => { if (await run(() => api.post("/security/networks", { kind, name, cidr }), t("networks.addedOne"))) onClose(); };
  return (
    <Dialog icon="network" title={t("networks.add")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("networks.add")}</Button></>}>
      {failure}
      <Segmented label={t("networks.kind")} value={kind} onChange={setKind} options={[{ value: "trusted", label: t("networks.trusted") }, { value: "blocked", label: t("networks.blocked") }]} />
      <Field label={t(kind === "trusted" ? "networks.name" : "networks.note")} error={fieldError("name")} hint={kind === "blocked" ? t("networks.noteHint") : undefined}>
        <TextInput value={name} maxLength={100} required={kind === "trusted"} onChange={(e) => { setName(e.target.value); touch("name"); }} />
      </Field>
      <Field label={t("networks.address")} error={fieldError("cidr")} hint={t("networks.addressHint")}>
        <TextInput ltr required value={cidr} onChange={(e) => { setCidr(e.target.value); touch("cidr"); }} />
      </Field>
    </Dialog>
  );
}

function Remove({ network: x, onClose }: { network: Network; onClose: () => void }) {
  const { t } = useI18n();
  const { busy, run, failure } = useAction("inline");
  const label = x.kind === "trusted" ? x.name : shown(x.cidr);
  const submit = async () => { if (await run(() => api.delete(`/security/networks/${x.id}`), t("networks.removed", { name: label }))) onClose(); };
  return (
    <Dialog icon="network" tone="warn" title={t("networks.removeAsk", { name: label })} description={t(x.kind === "trusted" ? "networks.removeTrusted" : "networks.removeBlocked")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={busy}>{t("networks.remove")}</Button></>}>
      {failure}
    </Dialog>
  );
}
