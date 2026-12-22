import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, Card, Checkbox, cx, Dialog, Field, IconTile, Menu, PasswordInput, Select, SettingRow, Switch, Table, TextInput, type IconName } from "@riwaq/ui";
import { MeetProblem, MeetTop, SaveBar, SideMenu, useMayMeet } from "../components/meet-parts";
import { api } from "../lib/api";
import { fromMeet, relayForm, relayUrls, type MeetMedia, type MeetSettings, type Mode, type Relay, type RelayResult, type Server } from "../lib/meet";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/meet-media";

export function clientLoader({ request: { signal } }: Route.ClientLoaderArgs) {
  return fromMeet(async () => {
    const [settings, servers, relays] = await Promise.all([
      api.get<MeetSettings>("/meet/settings", undefined, signal), api.get<{ items: Server[] }>("/meet/servers", undefined, signal), api.get<{ items: Relay[] }>("/meet/relays", undefined, signal),
    ]);
    return { media: settings.media, servers: servers.items, relays: relays.items };
  });
}

const SECTIONS = ["modes", "quality", "network"] as const;
type Section = (typeof SECTIONS)[number];
const MODES: { mode: Mode; icon: IconName }[] = [{ mode: "direct", icon: "waypoints" }, { mode: "host", icon: "radio-tower" }, { mode: "sfu", icon: "server" }];

export default function MeetMediaPage({ loaderData: { data, problem }, params }: Route.ComponentProps) {
  const { t } = useI18n();
  const section = SECTIONS.find((s) => s === params.section) ?? "modes";
  return (
    <>
      <title>{`${t("meet.media")} · Riwaq Admin`}</title>
      <MeetTop title={t("meet.media")} />
      {data ? <Editor saved={data.media} servers={data.servers} relays={data.relays} section={section} /> : <MeetProblem problem={problem} />}
    </>
  );
}

const withCurrent = (values: number[], current: number) => [...new Set([...values, current])].sort((a, b) => a - b);

function Editor({ saved, servers, relays, section }: { saved: MeetMedia; servers: Server[]; relays: Relay[]; section: Section }) {
  const { t } = useI18n();
  const may = useMayMeet()("change");
  const [m, setM] = useState(saved);
  const [off, setOff] = useState(false);
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const changed = JSON.stringify(m) !== JSON.stringify(saved);
  const set = (patch: Partial<MeetMedia>) => { for (const k of Object.keys(patch)) touch(k); touch("host"); touch("screen"); setM((x) => ({ ...x, ...patch })); };
  const up = servers.filter((s) => s.state === "active" && s.health?.up).length;
  const allow = (mode: Mode, on: boolean) => {
    const allowed = MODES.map((x) => x.mode).filter((x) => (x === mode ? on : m.allowed.includes(x)));
    set({ allowed, default: m.default !== "auto" && !allowed.includes(m.default) ? "auto" : m.default });
  };
  const number = (key: "directMax" | "hostMax" | "hostMinCores" | "hostMinUplinkKbps" | "hostStreamKbps", values: number[], label: (n: number) => string) => (
    <Select aria-label={t(`meet.m.${key}`)} className="w-180" disabled={!may} value={String(m[key])} onChange={(e) => set({ [key]: Number(e.target.value) })} options={withCurrent(values, m[key]).map((n) => ({ value: String(n), label: label(n) }))} />
  );
  const toggle = (key: "organizerChooses" | "hostOnBattery" | "hostMobile" | "simulcast" | "audioFirst" | "noiseReduction" | "backgroundsBlur", hint?: string) => (
    <SettingRow title={t(`meet.m.${key}`)} hint={hint}><Switch label={t(`meet.m.${key}`)} checked={m[key]} disabled={!may} onChange={(v) => set({ [key]: v })} /></SettingRow>
  );
  const mbps = (n: number) => t("meet.mbps", { n: n / 1000 });
  return (
    <SideMenu label={t("meet.media")} items={SECTIONS.map((s) => ({ to: s === "modes" ? "/meet/media" : `/meet/media/${s}`, label: t(`meet.sections.${s}`), end: true }))}>
      {!may && <Alert title={t("meet.viewOnly")}>{t("meet.viewOnlyHint")}</Alert>}
      {failure}
      {section === "modes" && (
        <>
          <div>
            <h2 className="text-card">{t("meet.m.allowed")}</h2>
            <p className="text-small text-muted">{t("meet.m.fromNext")}</p>
          </div>
          {(m.allowed.length === 0 || fieldError("allowed")) && <Alert tone="bad" title={t("meet.m.oneMode")}>{t("meet.m.oneModeHint")}</Alert>}
          {MODES.map(({ mode, icon }) => {
            const on = m.allowed.includes(mode);
            return (
              <div key={mode} className="flex items-start gap-14 rounded-lg bg-surface p-16 ring-1 ring-line ring-inset">
                <span className="mt-8"><Checkbox hideLabel label={t(`meet.modes.${mode}`)} disabled={!may} checked={on} onChange={(v) => (mode === "direct" && !v ? setOff(true) : allow(mode, v))} /></span>
                <IconTile icon={icon} size={40} />
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-8 text-small font-medium">{t(`meet.modes.${mode}`)}{mode === "sfu" && (up > 0 ? <Badge tone="ok">{t("meet.serversN", { count: up })}</Badge> : <Badge tone="bad">{t("meet.m.noServer")}</Badge>)}{mode === "host" && <Badge>{t("meet.m.upTo", { count: m.hostMax })}</Badge>}</p>
                  <p className="text-small text-muted">{t(`meet.m.${mode}Hint`)}</p>
                  <p className="text-caption text-muted">{t(`meet.m.${mode}Note`)}</p>
                </div>
              </div>
            );
          })}
          <Card>
            <SettingRow title={t("meet.m.default")} hint={t("meet.m.defaultHint")}>
              <Select aria-label={t("meet.m.default")} className="w-180" disabled={!may} value={m.default} onChange={(e) => set({ default: e.target.value as MeetMedia["default"] })} options={["auto", ...m.allowed].map((v) => ({ value: v, label: t(`meet.modes.${v}`) }))} />
            </SettingRow>
            {toggle("organizerChooses")}
            <SettingRow title={t("meet.m.directMax")} hint={t("meet.m.directMaxHint")}>{number("directMax", [2, 3, 4], (n) => t("meet.peopleN", { count: n }))}</SettingRow>
          </Card>
          {m.allowed.includes("host") && (
            <Card title={t("meet.m.hostTitle")}>
              <p className="mb-6 text-small text-muted">{t("meet.m.hostTitleHint")}</p>
              {fieldError("host") && <Alert tone="bad" title={t("meet.m.outOfRange")} />}
              <SettingRow title={t("meet.m.hostMax")}>{number("hostMax", [3, 4, 5, 6, 8], (n) => t("meet.peopleN", { count: n }))}</SettingRow>
              <SettingRow title={t("meet.m.hostMinCores")}>{number("hostMinCores", [2, 4, 6, 8, 12], (n) => t("meet.coresN", { count: n }))}</SettingRow>
              <SettingRow title={t("meet.m.hostMinUplinkKbps")}>{number("hostMinUplinkKbps", [2000, 5000, 10000, 20000], mbps)}</SettingRow>
              <SettingRow title={t("meet.m.hostStreamKbps")} hint={t("meet.m.hostStreamKbpsHint")}>{number("hostStreamKbps", [400, 800, 1200, 2000], mbps)}</SettingRow>
              {toggle("hostOnBattery")}
              {toggle("hostMobile")}
            </Card>
          )}
        </>
      )}
      {section === "quality" && (
        <Card>
          <SettingRow title={t("meet.m.cameraHeight")}><Select aria-label={t("meet.m.cameraHeight")} className="w-180" disabled={!may} value={String(m.cameraHeight)} onChange={(e) => set({ cameraHeight: Number(e.target.value) })} options={[360, 540, 720, 1080].map((n) => ({ value: String(n), label: `${n}p` }))} /></SettingRow>
          <SettingRow title={t("meet.m.screenHeight")}>
            <span className="flex gap-8">
              <Select aria-label={t("meet.m.screenHeight")} className="w-120" disabled={!may} value={String(m.screenHeight)} onChange={(e) => set({ screenHeight: Number(e.target.value) })} options={[720, 1080, 1440].map((n) => ({ value: String(n), label: `${n}p` }))} />
              <Select aria-label={t("meet.m.screenFps")} className="w-160" disabled={!may} value={String(m.screenFps)} onChange={(e) => set({ screenFps: Number(e.target.value) })} options={[5, 10, 15, 30].map((n) => ({ value: String(n), label: t("meet.fps", { n }) }))} />
            </span>
          </SettingRow>
          {toggle("simulcast", t("meet.m.simulcastHint"))}
          {toggle("audioFirst", t("meet.m.audioFirstHint"))}
          <SettingRow title={t("meet.m.maxUploadKbps")}><Select aria-label={t("meet.m.maxUploadKbps")} className="w-180" disabled={!may} value={String(m.maxUploadKbps)} onChange={(e) => set({ maxUploadKbps: Number(e.target.value) })} options={withCurrent([500, 1000, 1500, 2500, 4000, 8000], m.maxUploadKbps).map((n) => ({ value: String(n), label: mbps(n) }))} /></SettingRow>
          {toggle("noiseReduction", t("meet.m.onDevice"))}
          {toggle("backgroundsBlur", t("meet.m.onDevice"))}
        </Card>
      )}
      {section === "network" && <Network relays={relays} />}
      <SaveBar show={may && changed} busy={busy} onReset={() => setM(saved)} onSave={() => void run(() => api.put("/meet/settings/media", m), t("meet.mediaSaved"))} />
      {off && (
        <Dialog icon="waypoints" tone="warn" title={t("meet.m.offTitle")} description={t("meet.m.offHint")} onClose={() => setOff(false)} onSubmit={() => { allow("direct", false); setOff(false); }}
          footer={<><Button kind="ghost" onClick={() => setOff(false)}>{t("shell.cancel")}</Button><Button type="submit">{t("meet.m.turnOff")}</Button></>} />
      )}
    </SideMenu>
  );
}

function Network({ relays }: { relays: Relay[] }) {
  const { t } = useI18n();
  const may = useMayMeet();
  const { busy, run } = useAction();
  const [edit, setEdit] = useState<Relay | "new" | null>(null), [remove, setRemove] = useState<Relay | null>(null);
  const [results, setResults] = useState<Record<string, RelayResult[] | undefined>>({}), [testing, setTesting] = useState("");
  const removing = useAction("inline");
  const test = async (r: Relay) => {
    setTesting(r.id);
    await run(async () => { const { items } = await api.post<{ items: RelayResult[] }>(`/meet/relays/${r.id}/test`); setResults((x) => ({ ...x, [r.id]: items })); }, "");
    setTesting("");
  };
  const name = (r: Relay) => (r.builtin ? t("meet.n.builtin") : r.name);
  const state = (r: Relay) => {
    const got = results[r.id];
    if (!r.enabled) return <Badge>{t("meet.n.off")}</Badge>;
    if (!got) return <span className="text-muted">{t("meet.n.notTested")}</span>;
    return <ul className="flex flex-col gap-4">{got.map((g) => <li key={g.url} className="text-caption"><span className={cx("font-medium", g.ok ? "text-ok" : "text-bad")}>{g.ok ? t("meet.n.works", { n: g.ms ?? 0 }) : t(`meet.n.fail_${g.error}`)}</span> <bdi dir="ltr" className="text-muted">{g.url.split(":")[0]}{g.url.includes("transport=") && ` ${g.url.split("transport=")[1]}`}</bdi></li>)}</ul>;
  };
  const kinds = (r: Relay) => { const f = relayForm(r.urls); return [f.udp && "UDP", f.tcp && "TCP", f.tls && "TLS"].filter(Boolean).join(", ") || "STUN"; };
  return (
    <>
      <Card title={t("meet.n.relays")} action={may("create") && <Button kind="secondary" icon="plus" onClick={() => setEdit("new")}>{t("meet.n.add")}</Button>}>
        <p className="mb-12 text-small text-muted">{t("meet.n.relaysHint")}</p>
        <Table flat label={t("meet.n.relays")} rows={relays} rowKey={(r) => r.id} empty={<Alert tone="warn" title={t("meet.n.none")}>{t("meet.n.noneHint")}</Alert>} columns={[
          { key: "name", header: t("meet.relay"), cell: (r) => <span className="font-medium"><bdi>{name(r)}</bdi></span> },
          { key: "at", header: t("meet.address"), secondary: true, cell: (r) => <bdi dir="ltr">{relayForm(r.urls).host}</bdi> },
          { key: "kinds", header: t("meet.n.protocols"), secondary: true, cell: (r) => <bdi dir="ltr">{kinds(r)}</bdi> },
          { key: "state", header: t("meet.state"), cell: state },
          { key: "do", header: <span className="sr-only">{t("meet.actions")}</span>, className: "w-140 text-end", cell: (r) => (
            <span className="flex items-center justify-end gap-4">
              {may("change") && <Button kind="ghost" loading={testing === r.id} disabled={busy} onClick={() => void test(r)}>{t("meet.test")}</Button>}
              {!r.builtin && (may("change") || may("delete")) && <Menu label={t("meet.actions")} items={[...(may("change") ? [{ label: t("meet.edit"), icon: "pencil" as const, onSelect: () => setEdit(r) }] : []), ...(may("delete") ? [{ label: t("meet.remove"), icon: "trash-2" as const, danger: true, onSelect: () => setRemove(r) }] : [])]} />}
            </span>
          ) },
        ]} />
      </Card>
      <Card>
        <SettingRow title={t("meet.n.stun")} hint={t("meet.n.stunHint")}><Badge tone={relays.some((r) => r.enabled) ? "ok" : "neutral"}>{t(relays.some((r) => r.builtin) ? "meet.n.stunBuiltin" : relays.some((r) => r.enabled) ? "meet.n.stunYours" : "meet.n.stunNone")}</Badge></SettingRow>
        <SettingRow title={t("meet.n.credentials")} hint={t("meet.n.credentialsHint")} />
      </Card>
      {edit && <EditRelay relay={edit === "new" ? null : edit} onClose={() => setEdit(null)} onSaved={(id) => { setEdit(null); if (id) void test({ id } as Relay); }} />}
      {remove && (
        <Dialog icon="trash-2" tone="bad" title={t("meet.n.removeTitle", { name: remove.name })} description={t("meet.n.removeHint")} onClose={() => setRemove(null)}
          onSubmit={() => void removing.run(() => api.delete(`/meet/relays/${remove.id}`), t("meet.removed")).then((ok) => ok && setRemove(null))}
          footer={<><Button kind="ghost" onClick={() => setRemove(null)}>{t("shell.cancel")}</Button><Button kind="danger" type="submit" loading={removing.busy}>{t("meet.remove")}</Button></>}>{removing.failure}</Dialog>
      )}
    </>
  );
}

function EditRelay({ relay, onClose, onSaved }: { relay: Relay | null; onClose: () => void; onSaved: (id: string) => void }) {
  const { t } = useI18n();
  const { busy, run, fieldError, touch, failure } = useAction("inline");
  const [name, setName] = useState(relay?.name ?? ""), [secret, setSecret] = useState(""), [enabled, setEnabled] = useState(relay?.enabled ?? true);
  const [f, setF] = useState(relay ? relayForm(relay.urls) : { host: "", udp: true, tcp: false, tls: false });
  const save = async () => {
    let id = "";
    const body = { name, urls: relayUrls(f), secret, enabled };
    if (await run(async () => { ({ id } = relay ? await api.put<{ id: string }>(`/meet/relays/${relay.id}`, body) : await api.post<{ id: string }>("/meet/relays", body)); }, t("meet.n.saved"))) onSaved(enabled ? id : "");
  };
  return (
    <Dialog icon="route" title={t(relay ? "meet.n.editTitle" : "meet.n.addTitle")} onClose={onClose} onSubmit={() => void save()}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("meet.n.saveTest")}</Button></>}>
      {failure}
      <Field label={t("meet.name")} error={fieldError("name") && t("meet.errors.name")}><TextInput autoFocus value={name} maxLength={80} onChange={(e) => { touch("name"); setName(e.target.value); }} /></Field>
      <Field label={t("meet.address")} hint={t("meet.n.addressHint")} error={fieldError("urls") && t("meet.n.badAddress")}><TextInput ltr placeholder="turn.example.org:3478" value={f.host} onChange={(e) => { touch("urls"); setF({ ...f, host: e.target.value }); }} /></Field>
      <fieldset><legend className="mb-8 text-small font-medium">{t("meet.n.protocols")}</legend><div className="flex gap-18">{(["udp", "tcp", "tls"] as const).map((k) => <Checkbox key={k} label={k.toUpperCase()} checked={f[k]} onChange={(v) => { touch("urls"); setF({ ...f, [k]: v }); }} />)}</div></fieldset>
      <Field label={t("meet.n.secret")} hint={t(relay?.hasSecret ? "meet.n.secretKeep" : "meet.n.secretHint")} error={fieldError("secret") && t("meet.n.secretShort")}><PasswordInput autoComplete="new-password" value={secret} onChange={(e) => { touch("secret"); setSecret(e.target.value); }} /></Field>
      <SettingRow title={t("meet.n.use")}><Switch label={t("meet.n.use")} checked={enabled} onChange={setEnabled} /></SettingRow>
    </Dialog>
  );
}
