import { useState, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, Dialog, Icon, PageTitle, Tabs, type Tone } from "@riwaq/ui";
import { api, type Operation, type Release, type UpdatesView } from "../lib/api";
import { useMe } from "../lib/me";
import { Header } from "./header";
import { useAction } from "../lib/use-action";
import { requestKey, steady, useAgentNames } from "./monitoring-parts";

/** Updates belong to the whole installation: a department-wide permission does not reach them. */
export function useUpdatesMay() {
  const me = useMe();
  return (action: "view" | "change" = "view") => me.permissions.updates?.[action] === "all";
}

export function loadUpdates(signal: AbortSignal) {
  return steady("updates", () => api.get<UpdatesView>("/updates", undefined, signal), signal);
}

export function UpdatesTop({ actions }: { actions?: ReactNode }) {
  const { t } = useI18n();
  return (
    <>
      <Header><PageTitle title={t("updates.title")} /></Header>
      <Tabs label={t("updates.title")} actions={actions} items={[
        { to: "/updates", label: t("updates.tabs.available"), end: true },
        { to: "/updates/installed", label: t("updates.tabs.installed") },
        { to: "/updates/offline", label: t("updates.tabs.offline") },
        { to: "/updates/history", label: t("updates.tabs.history") },
        { to: "/updates/settings", label: t("updates.tabs.settings") },
      ]} />
    </>
  );
}

/** What stands between this installation and an update, said once at the top of every tab. */
export function UpdatesNotices({ v }: { v: UpdatesView }) {
  const { t } = useI18n();
  return (
    <>
      {v.agent.state === "absent" && <Alert tone="info" title={t("updates.noAgent")}>{t("updates.noAgentHint")}</Alert>}
      {v.agent.state === "unreachable" && <Alert tone="warn" title={t("monitor.unreachable")}>{t("updates.agentDownHint")}</Alert>}
      {v.running && (
        <Alert tone="info" title={t("updates.running")}
          action={<Link className="text-small font-medium text-violet" to={`/updates/operations/${v.running.id}`}>{t("updates.follow")}</Link>} />
      )}
    </>
  );
}

/** The component names the release manifest uses, in the reader's words. */
export function useComponentName() {
  const { t } = useI18n();
  const names = useAgentNames();
  return (id: string) => {
    const own = t(`updates.components.${id}`);
    return own === `updates.components.${id}` ? names.service(id) : own;
  };
}

export function notesOf(r: Release, lang: string) {
  return r.notes?.[lang] ?? r.notes?.en ?? [];
}

/** Operation families, as the Agent filters them: updates and offline package imports. */
export const UPDATE_KINDS = ["update", "release"];

/** How an update or an import ended, in one badge. */
export function UpdateResult({ op }: { op: Operation }) {
  const { t } = useI18n();
  let tone: Tone, key = op.state as string;
  if (op.state === "done") { tone = "ok"; key = op.kind === "release.import" ? "imported" : "installed"; }
  else if (op.state === "failed") {
    const code = op.failure?.code ?? "";
    tone = code === "rolled_back" ? "warn" : "bad";
    key = code === "rolled_back" ? "rolledBack" : code === "bad_signature" || code === "digest_mismatch" || code === "bad_package" ? "rejected" : code === "rollback_failed" ? "rollbackFailed" : "failed";
  } else tone = "info";
  return <Badge tone={tone}>{t(`updates.results.${key}`)}</Badge>;
}

/** Asks before an update: what happens to people, and that a backup comes first and a failure is undone. */
export function ConfirmUpdate({ version, from, downtime, onClose }: { version: string; from?: string; downtime?: string; onClose: () => void }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  const [key] = useState(requestKey);
  const submit = async () => {
    let op: Operation | undefined;
    if (await run(async () => { op = await api.post<Operation>(`/updates/${version}/apply`, { key }); }, "") && op) void navigate(`/updates/operations/${op.id}`);
  };
  return (
    <Dialog icon="package" width={520} title={t("updates.confirmTitle", { version: version })}
      description={downtime ? t("updates.confirmDowntime", { n: downtime }) : t("updates.confirmDowntimeUnknown")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("updates.start")}</Button></>}>
      {failure}
      <ul className="flex flex-col gap-10 text-small">
        {from && <li className="flex gap-10"><Icon name="arrow-up" size={18} /><span dir="ltr">{from} → {version}</span></li>}
        <li className="flex gap-10"><Icon name="archive" size={18} />{t("updates.confirmBackup")}</li>
        <li className="flex gap-10"><Icon name="rotate-ccw" size={18} />{t("updates.confirmRollback")}</li>
      </ul>
    </Dialog>
  );
}
