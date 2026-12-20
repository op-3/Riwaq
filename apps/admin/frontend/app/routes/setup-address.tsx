import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, ChoiceCard, Field, Segmented, TextArea, TextInput } from "@riwaq/ui";
import { AuthorityDetails, shortName, type Authority } from "../components/authority";
import { Panel, StepActions, StepTitle, submit, useSave } from "../components/setup-parts";
import { domainOf, hostsFor, next, previous, setupApi, type Address } from "../lib/setup";
import { useSetupState } from "./setup-shell";

type Reach = { host: string; state: "here" | "elsewhere" | "unknown"; addresses: string[] };

export default function AddressStep() {
  const { t } = useI18n();
  const { answers, certificate } = useSetupState();
  const [domain, setDomain] = useState(domainOf(answers.address));
  const [layout, setLayout] = useState<Address["layout"]>(answers.address?.layout ?? "single-domain");
  const [tls, setTls] = useState<Address["tls"]>(answers.address?.tls ?? "auto");
  const [reach, setReach] = useState<Reach[] | null>(null);
  const [cert, setCert] = useState({ certificate: "", key: "" });
  const save = useSave();
  const check = useSave();
  const upload = useSave();
  const address = { ...hostsFor(domain, layout), tls };
  const hosts = layout === "single-domain" ? [address.site!] : [address.portalHost!, address.adminHost!, address.ssoHost!];
  const valid = /^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$/i.test(domain.trim());

  const verify = () => check.run(async () => setReach((await setupApi.post<{ hosts: Reach[] }>("/check/address", address)).hosts));
  const all = reach && reach.length > 0 && reach.every((r) => r.state === "here");
  const fieldError = (n: string) => save.fieldError(n) ?? check.fieldError(n);
  return (
    <form onSubmit={submit(() => save.run(() => setupApi.put("/answers/address", address), next("address")))}>
      <StepTitle title={t("setup.addr.title")} />
      <Panel className="flex flex-col gap-16">
        <Segmented label={t("setup.addr.layout")} value={layout} onChange={(v) => { setLayout(v); setReach(null); }}
          options={[{ value: "single-domain", label: t("setup.addr.single") }, { value: "subdomains", label: t("setup.addr.sub") }]} />
        <p className="text-small text-muted">{t(layout === "single-domain" ? "setup.addr.singleHint" : "setup.addr.subHint")}</p>
        <Field label={t("setup.addr.domain")} error={fieldError("site") ?? fieldError("portalHost") ?? fieldError("adminHost") ?? fieldError("ssoHost")} ok={all || undefined}
          hint={reach ? (all ? t("setup.addr.here") : t("setup.addr.notHere")) : t("setup.addr.domainHint")}>
          <TextInput ltr required placeholder="workspace.example.om" value={domain} onChange={(e) => { setDomain(e.target.value); setReach(null); save.touch("site"); }} />
        </Field>
        <p className="text-small text-muted"><bdi dir="ltr">{valid ? hosts.map((h) => (layout === "single-domain" ? `${h}, ${h}/admin, ${h}/sso` : h)).join(", ") : ""}</bdi></p>
        {reach?.some((r) => r.state !== "here") && (
          <Alert tone="warn" title={t("setup.addr.checkTitle")}>
            <ul className="mt-4">{reach.map((r) => <li key={r.host}><bdi dir="ltr">{r.host}</bdi>: {t(`setup.addr.reach.${r.state}`, { addresses: r.addresses.join(", ") })}</li>)}</ul>
          </Alert>
        )}
        <div><Button kind="secondary" icon="globe" disabled={!valid} loading={check.busy} onClick={verify}>{t("setup.addr.check")}</Button></div>
        {check.failure}
      </Panel>
      <h2 className="mt-28 mb-12 text-card font-medium">{t("setup.addr.https")}</h2>
      <div className="flex flex-col gap-12">
        <ChoiceCard name="tls" checked={tls === "auto"} onChange={() => setTls("auto")} icon="shield-check" title={t("setup.addr.auto")} hint={t("setup.addr.autoHint")} />
        <ChoiceCard name="tls" checked={tls === "own"} onChange={() => setTls("own")} icon="upload" title={t("setup.addr.own")} hint={t("setup.addr.ownHint")} />
      </div>
      {tls === "own" && (
        <Panel className="mt-12 flex flex-col gap-16">
          {certificate && !certificate.problem ? <Alert tone="ok" title={t("setup.addr.certOk")} /> : certificate ? <Alert tone="warn" title={t(`setup.field.${certificate.problem}`)} /> : null}
          <Field label={t("setup.addr.certificate")} hint={t("setup.addr.certificateHint")} error={upload.fieldError("certificate")}>
            <TextArea dir="ltr" rows={5} className="font-mono text-caption" value={cert.certificate} onChange={(e) => setCert({ ...cert, certificate: e.target.value })} />
          </Field>
          <Field label={t("setup.addr.key")} hint={t("setup.addr.keyHint")}>
            <TextArea dir="ltr" rows={5} className="font-mono text-caption" value={cert.key} onChange={(e) => setCert({ ...cert, key: e.target.value })} />
          </Field>
          <div>
            <Button kind="secondary" icon="upload" disabled={!valid || !cert.certificate || !cert.key} loading={upload.busy}
              onClick={() => upload.run(async () => { await setupApi.put("/answers/address", { ...address, tls: "auto" }); await setupApi.put("/certificate", cert); setCert({ certificate: "", key: "" }); })}>
              {t("setup.addr.upload")}
            </Button>
          </div>
          {upload.failure}
        </Panel>
      )}
      {fieldError("certificate") && <div className="mt-12"><Alert tone="bad" title={t("setup.field.needed")} /></div>}
      <Authorities />
      {save.failure}
      <StepActions back={previous("address")}><Button type="submit" disabled={!valid} loading={save.busy}>{t("setup.continue")}</Button></StepActions>
    </form>
  );
}

/** The organization's own certificate authorities: optional, shown before they are kept, handed to the Agent on install. */
function Authorities() {
  const { t } = useI18n();
  const { authorities } = useSetupState();
  const [pem, setPem] = useState("");
  const [seen, setSeen] = useState<Authority[] | null>(null);
  const check = useSave();
  const save = useSave();
  const put = (list: string[]) => setupApi.put("/answers/authorities", { pem: list.join("\n") });
  const inspect = () => check.run(async () => setSeen((await setupApi.post<{ items: Authority[] }>("/check/authorities", { pem })).items));
  const keep = () => save.run(async () => { await put([...authorities.map((a) => a.pem), pem]); setPem(""); setSeen(null); });
  return (
    <section className="mt-28">
      <h2 className="mb-4 text-card font-medium">{t("setup.addr.authorities")}</h2>
      <p className="mb-12 text-small text-muted">{t("setup.addr.authoritiesHint")}</p>
      <Panel className="flex flex-col gap-16">
        {authorities.map((a) => (
          <div key={a.fingerprint} className="flex flex-col gap-8 border-b border-line pb-16">
            <div className="flex items-center justify-between gap-12">
              <span className="truncate font-medium"><bdi>{shortName(a.subject)}</bdi></span>
              <Button kind="ghost" loading={save.busy} onClick={() => save.run(() => put(authorities.filter((x) => x.fingerprint !== a.fingerprint).map((x) => x.pem)))}>{t("setup.addr.removeAuthority")}</Button>
            </div>
            <AuthorityDetails authority={a} />
          </div>
        ))}
        {seen ? (
          <>
            <p className="text-small font-medium">{t("authorities.review")}</p>
            {seen.map((a) => <div key={a.fingerprint} className="rounded-md border border-line p-12"><AuthorityDetails authority={a} /></div>)}
            <div className="flex gap-8">
              <Button kind="secondary" icon="shield-check" loading={save.busy} onClick={keep}>{t("setup.addr.saveAuthorities")}</Button>
              <Button kind="ghost" onClick={() => setSeen(null)}>{t("shell.cancel")}</Button>
            </div>
          </>
        ) : (
          <>
            <Field label={t("authorities.paste")} hint={t("authorities.pasteHint")} error={check.fieldError("pem") ?? save.fieldError("pem")}>
              <TextArea dir="ltr" rows={5} className="font-mono text-caption" value={pem} onChange={(e) => { setPem(e.target.value); check.touch("pem"); }} />
            </Field>
            <div><Button kind="secondary" icon="search" disabled={!pem.trim()} loading={check.busy} onClick={inspect}>{t("authorities.check")}</Button></div>
          </>
        )}
        {check.failure}{save.failure}
      </Panel>
    </section>
  );
}
