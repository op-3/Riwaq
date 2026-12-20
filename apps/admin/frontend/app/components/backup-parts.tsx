import { useState, type ReactNode } from "react";
import { useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, ChoiceCard, Dialog, PageTitle, Tabs, type Tone } from "@riwaq/ui";
import { api, type Backup, type BackupsView, type Operation } from "../lib/api";
import { useMe } from "../lib/me";
import { useAction } from "../lib/use-action";
import { Header } from "./header";
import { requestKey, steady } from "./monitoring-parts";

/** Backups hold the whole installation: a department-wide permission does not reach them. */
export function useBackupMay() {
  const me = useMe();
  return (action: "view" | "change" | "create" | "delete" = "view") => me.permissions.backup?.[action] === "all";
}

export function loadBackups(signal: AbortSignal) {
  return steady("backups", () => api.get<BackupsView>("/backups", undefined, signal), signal);
}

export function BackupTop({ actions }: { actions?: ReactNode }) {
  const { t } = useI18n();
  return (
    <>
      <Header><PageTitle title={t("backup.title")} /></Header>
      <Tabs label={t("backup.title")} actions={actions} items={[
        { to: "/backup", label: t("backup.tabs.overview"), end: true },
        { to: "/backup/history", label: t("backup.tabs.history") },
        { to: "/backup/settings", label: t("backup.tabs.settings") },
      ]} />
    </>
  );
}

export function BackupNotices({ v }: { v: BackupsView }) {
  const { t } = useI18n();
  return (
    <>
      {v.agent.state === "absent" && <Alert tone="info" title={t("backup.noAgent")}>{t("backup.noAgentHint")}</Alert>}
      {v.agent.state === "unreachable" && <Alert tone="warn" title={t("monitor.unreachable")}>{t("backup.agentDownHint")}</Alert>}
    </>
  );
}

/** Whether every copy that should exist does: the local file, and the second one when a second place is set up. */
export function copyState(b: Backup, second: boolean): { tone: Tone; key: "verified" | "secondMissing" | "notVerified" } {
  if (!b.verifiedAt) return { tone: "bad", key: "notVerified" };
  if (second && b.copies?.second?.state !== "done") return { tone: "warn", key: "secondMissing" };
  return { tone: "ok", key: "verified" };
}

export function BackupState({ b, second }: { b: Backup; second: boolean }) {
  const { t } = useI18n();
  const s = copyState(b, second);
  return <Badge tone={s.tone}>{t(`backup.states.${s.key}`)}</Badge>;
}

export function took(b: Backup) {
  return Math.max(0, Math.round((new Date(b.ended).getTime() - new Date(b.created).getTime()) / 1000));
}

/** Back up now: everything, or the databases alone, which is quicker. */
export function BackUpNow({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { busy, run, failure } = useAction("inline");
  const [scope, setScope] = useState<"everything" | "database">("everything");
  const [key] = useState(requestKey);
  const submit = async () => {
    let op: Operation | undefined;
    if (await run(async () => { op = await api.post<Operation>("/backups", { scope, key }); }, "") && op) void navigate(`/backup/operations/${op.id}`);
  };
  return (
    <Dialog icon="archive" width={520} title={t("backup.nowTitle")} description={t("backup.nowHint")} onClose={onClose} onSubmit={submit}
      footer={<><Button kind="ghost" onClick={onClose}>{t("shell.cancel")}</Button><Button type="submit" loading={busy}>{t("backup.start")}</Button></>}>
      {failure}
      <div className="flex flex-col gap-12">
        <ChoiceCard name="scope" icon="server" checked={scope === "everything"} onChange={() => setScope("everything")} title={t("backup.scopes.everything")} hint={t("backup.scopes.everythingHint")} />
        <ChoiceCard name="scope" icon="database" checked={scope === "database"} onChange={() => setScope("database")} title={t("backup.scopes.database")} hint={t("backup.scopes.databaseHint")} />
      </div>
    </Dialog>
  );
}
