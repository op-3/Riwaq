import type { ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { ApiError } from "@riwaq/api-client";
import { Alert, PageTitle, Progress, Tabs } from "@riwaq/ui";
import { api, type DrivePolicy, type DriveReport } from "../lib/api";
import { useCan, useMe } from "../lib/me";
import { Header } from "./header";

export function DriveTop({ actions }: { actions?: ReactNode }) {
  const { t } = useI18n();
  const can = useCan();
  return (
    <>
      <Header><PageTitle title={t("drive.title")} /></Header>
      <Tabs label={t("drive.title")} actions={actions} items={[
        { to: "/drive", label: t("drive.tabs.overview"), end: true },
        { to: "/drive/quotas", label: t("drive.tabs.quotas") },
        { to: "/drive/shared", label: t("drive.tabs.shared") },
        { to: "/drive/sharing", label: t("drive.tabs.sharing") },
        { to: "/drive/files", label: t("drive.tabs.files") },
        { to: "/drive/storage", label: t("drive.tabs.storage") },
        ...(can("audit", "view") ? [{ to: "/drive/activity", label: t("drive.tabs.activity") }] : []),
      ]} />
    </>
  );
}

export type Loaded = { report: DriveReport | null; problem: "absent" | "unreachable" | null };

/** Drive's figures, or why there are none: Drive is not installed, or did not answer. Other errors are thrown. */
export async function loadReport(signal: AbortSignal): Promise<Loaded> {
  try {
    return { report: await api.get<DriveReport>("/drive/report", undefined, signal), problem: null };
  } catch (e) {
    if (e instanceof ApiError && e.code === "drive_absent") return { report: null, problem: "absent" };
    if (e instanceof ApiError && e.code === "drive_unreachable") return { report: null, problem: "unreachable" };
    throw e;
  }
}

export function NoReport({ problem }: { problem: Loaded["problem"] }) {
  const { t } = useI18n();
  if (problem === "absent") return <Alert tone="info" title={t("drive.absent")}>{t("drive.absentHint")}</Alert>;
  if (problem === "unreachable") return <Alert tone="warn" title={t("drive.unreachable")}>{t("drive.unreachableHint")}</Alert>;
  return null;
}

export function Measured({ at }: { at: string }) {
  const { t, format } = useI18n();
  return <p className="mt-16 text-small text-muted">{t("drive.measured", { when: format.dateTime(at) })}</p>;
}

/** "840 GB of 1 TB" over a bar, or the size alone where there is no limit. */
export function UsedOf({ used, quota, label }: { used: number; quota: number | null; label: string }) {
  const { t, format } = useI18n();
  return (
    <div className="min-w-0">
      <p className="text-caption text-muted">{quota ? t("drive.usedOf", { used: format.bytes(used), quota: format.bytes(quota) }) : <>{format.bytes(used)} · {t("drive.noLimit")}</>}</p>
      {quota ? <Progress className="mt-6" label={label} value={(used / quota) * 100} /> : null}
    </div>
  );
}

export function loadPolicy(signal: AbortSignal) {
  return api.get<DrivePolicy>("/drive/policy", undefined, signal);
}

/** What the rules pages send: the whole policy, as Admin keeps it. */
export const policyInput = (p: DrivePolicy) => ({
  outsideLinks: p.outsideLinks, linkDays: p.linkDays, linkPassword: p.linkPassword, linkDownload: p.linkDownload, maxFileBytes: p.maxFileBytes,
  blockedExtensions: p.blockedExtensions, trashDays: p.trashDays, versionsKept: p.versionsKept, versionDays: p.versionDays, scan: p.scan,
});

export function useMayChangeDrive() {
  const me = useMe();
  return me.permissions.drive?.change === "all";
}
