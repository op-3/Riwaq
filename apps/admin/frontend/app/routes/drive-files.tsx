import { useState, type ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, ButtonLink, Card, DataList, Field, Icon, Select, SettingRow, StateMessage, Switch, Table, TextInput, TwoLine } from "@riwaq/ui";
import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import { DriveTop, loadPolicy, loadReport, Measured, policyInput, useMayChangeDrive } from "../components/drive-parts";
import { api, type DrivePolicy, type DriveReport, type Operation } from "../lib/api";
import { toBytes, toGb } from "../lib/gb";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/drive-files";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const [policy, loaded] = await Promise.all([loadPolicy(request.signal), loadReport(request.signal)]);
  return { policy, report: loaded.report ?? null };
}

type Saved = DrivePolicy & { scanner?: Operation; scannerError?: string };

const TRASH = [1, 7, 14, 30, 60, 90, 180, 365];
const KEPT = [1, 5, 10, 25, 50, 100, 250];
const VERSION_DAYS = [7, 30, 90, 180, 365, 730, 1825];
const list = (values: number[], current: number) => [...new Set([...values, current])].sort((a, b) => a - b);

export default function DriveFiles({ loaderData: { policy, report } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const versionBytes = report?.versionBytes ?? null;
  const [scanOp, setScanOp] = useState<string | null>(null);
  const may = useMayChangeDrive();
  const [p, setP] = useState<DrivePolicy>(policy);
  const [largest, setLargest] = useState(toGb(policy.maxFileBytes));
  const [ext, setExt] = useState("");
  const { busy, run, failure, fieldError, touch } = useAction("inline");
  const input = { ...policyInput(p), maxFileBytes: toBytes(largest) };
  const changed = JSON.stringify(input) !== JSON.stringify(policyInput(policy));
  const save = () => void run(() => api.put<Saved>("/drive/policy", { ...input, key: crypto.randomUUID() }), (r) => {
    setScanOp(r.scanner?.id ?? null);
    if (r.scannerError) {
      const key = `error.${r.scannerError}`, reason = t(key, { detail: "" });
      return t("drive.scanNoAgent", { reason: reason === key ? t("error.agent_unreachable") : reason });
    }
    if (r.scanner) return t(r.scan === "required" ? "drive.scanStarting" : "drive.scanStopping");
    return t("drive.saved");
  });
  const set = (patch: Partial<DrivePolicy>) => setP({ ...p, ...patch });
  const addExt = () => {
    const e = ext.trim().toLowerCase().replace(/^\./, "");
    if (e && !p.blockedExtensions.includes(e)) set({ blockedExtensions: [...p.blockedExtensions, e] });
    setExt("");
    touch("blockedExtensions");
  };
  return (
    <>
      <title>{`${t("drive.tabs.files")} · Riwaq Admin`}</title>
      <DriveTop actions={may && <Button disabled={!changed} loading={busy} onClick={save}>{t("shell.save")}</Button>} />
      {failure}
      <div className="grid items-start gap-16 lg:grid-cols-2">
        <Card title={t("drive.uploads")}>
          <Field label={t("drive.largest")} hint={t("drive.largestHint")} error={fieldError("maxFileBytes") && t("drive.largestRange")}>
            <TextInput ltr inputMode="decimal" disabled={!may} value={largest} onChange={(e) => { setLargest(e.target.value); touch("maxFileBytes"); }} />
          </Field>
          <h3 className="mt-20 mb-10 text-small text-muted">{t("drive.blocked")}</h3>
          {p.blockedExtensions.length === 0 && <p className="mb-10 text-small text-muted">{t("drive.blockedNone")}</p>}
          <ul className="flex flex-wrap items-center gap-8">
            {p.blockedExtensions.map((e) => (
              <li key={e} className="flex items-center gap-4 rounded-pill bg-bad-bg py-6 ps-12 pe-8 text-small text-bad">
                <bdi dir="ltr">.{e}</bdi>
                {may && <button type="button" aria-label={t("drive.remove", { ext: e })} className="rounded-pill p-2 hover:bg-bad/10" onClick={() => set({ blockedExtensions: p.blockedExtensions.filter((x) => x !== e) })}><Icon name="x" size={14} /></button>}
              </li>
            ))}
          </ul>
          {may && (
            <form className="mt-12 flex items-end gap-8" onSubmit={(e) => { e.preventDefault(); addExt(); }}>
              <Field className="flex-1" label={t("drive.addType")} error={fieldError("blockedExtensions") && t("drive.badType")}>
                <TextInput ltr value={ext} maxLength={17} onChange={(e) => setExt(e.target.value)} />
              </Field>
              <Button type="submit" kind="secondary" icon="plus" disabled={!ext.trim()}>{t("drive.add")}</Button>
            </form>
          )}
        </Card>
        <div className="flex flex-col gap-16">
          <Card title={t("drive.trash")}>
            <Field label={t("drive.trashAfter")}>
              <Select disabled={!may} value={String(p.trashDays)} onChange={(e) => set({ trashDays: Number(e.target.value) })} options={list(TRASH, p.trashDays).map((n) => ({ value: String(n), label: t("drive.days", { count: n }) }))} />
            </Field>
          </Card>
          <Card title={t("drive.versions")}>
            <div className="grid gap-16 md:grid-cols-2">
              <Field label={t("drive.keepUpTo")}>
                <Select disabled={!may} value={String(p.versionsKept)} onChange={(e) => set({ versionsKept: Number(e.target.value) })} options={list(KEPT, p.versionsKept).map((n) => ({ value: String(n), label: t("drive.versionsN", { count: n }) }))} />
              </Field>
              <Field label={t("drive.keepFor")}>
                <Select disabled={!may} value={String(p.versionDays)} onChange={(e) => set({ versionDays: Number(e.target.value) })} options={list(VERSION_DAYS, p.versionDays).map((n) => ({ value: String(n), label: t("drive.days", { count: n }) }))} />
              </Field>
            </div>
            {versionBytes !== null && <p className="mt-14 text-small text-muted">{t("drive.versionsUse", { size: format.bytes(versionBytes) })}</p>}
          </Card>
        </div>
      </div>
      <div className="mt-16 grid items-start gap-16 lg:grid-cols-2">
        <Card title={t("drive.scanTitle")}>
          <SettingRow title={t("drive.scanRequired")} hint={t("drive.scanHint")}>
            <Switch label={t("drive.scanRequired")} disabled={!may} checked={p.scan === "required"} onChange={(on) => set({ scan: on ? "required" : "off" })} />
          </SettingRow>
          {scanOp && <div className="mt-12"><ButtonLink kind="secondary" to={`/monitoring/agent/operations/${scanOp}`}>{t("drive.follow")}</ButtonLink></div>}
        </Card>
        {report && <ScanState report={report} />}
      </div>
      {report && <Locked report={report} />}
    </>
  );
}

function ScanState({ report: { scan, at } }: { report: DriveReport }) {
  const { t, format } = useI18n();
  const state = !scan.required && !scan.reachable
    ? <Badge>{t("drive.scannerNone")}</Badge>
    : scan.reachable ? <Badge tone="ok">{t("drive.scannerUp")}</Badge> : <Badge tone="bad">{t("drive.scannerDown")}</Badge>;
  const rows: [ReactNode, ReactNode][] = [[t("drive.scanner"), state]];
  if (scan.engine) rows.push([t("drive.signatures"), <bdi dir="ltr" key="e" className="break-all">{scan.engine}</bdi>]);
  rows.push(
    [t("drive.scanPending"), <span key="p">{format.number(scan.pending)}{scan.oldestPending && <span className="ms-8 text-muted">{t("drive.scanOldest", { when: format.ago(scan.oldestPending) })}</span>}</span>],
    [t("drive.scanInfected"), format.number(scan.infected)],
    [t("drive.scanFailed"), format.number(scan.failed)],
    [t("drive.scanClean"), format.number(scan.clean)],
  );
  return (
    <div className="flex flex-col gap-16">
      {scan.required && !scan.reachable && <Alert tone="warn" title={t("drive.scanDownTitle")}>{t("drive.scanDownHint")}</Alert>}
      <Card title={t("drive.scanner")}>
        <DataList rows={rows} />
        <Measured at={at} />
      </Card>
    </div>
  );
}

function Locked({ report: { locked } }: { report: DriveReport }) {
  const { t, format } = useI18n();
  return (
    <Card className="mt-16" title={t("drive.lockedTitle")}>
      <p className="mb-14 text-small text-muted">{t("drive.lockedHint")}</p>
      <Table flat label={t("drive.lockedTitle")} rows={locked} rowKey={(f) => `${f.itemId}-${f.version}`} empty={<StateMessage art={emptyList} title={t("drive.lockedNone")} />} columns={[
        { key: "file", header: t("drive.file"), cell: (f) => <TwoLine title={<bdi>{f.name}</bdi>} sub={[f.drive ? t("drive.inDrive", { name: f.drive }) : t("drive.ownDrive"), format.bytes(f.size), f.inTrash ? t("drive.trashed") : ""].filter(Boolean).join(" · ")} lead={<Icon name="file-lock" size={24} className="text-bad" />} /> },
        { key: "found", header: t("drive.found"), cell: (f) => f.state === "infected" ? <Badge tone="bad"><bdi dir="ltr">{f.result}</bdi></Badge> : <Badge tone="warn">{t("drive.tooLarge")}</Badge> },
        { key: "owner", header: t("drive.owner"), secondary: true, cell: (f) => <bdi>{f.owner.name}</bdi> },
        { key: "by", header: t("drive.addedBy"), secondary: true, cell: (f) => <bdi>{f.by.name}</bdi> },
        { key: "at", header: t("drive.checkedAt"), cell: (f) => (f.at ? format.date(f.at) : "") },
      ]} />
    </Card>
  );
}
