import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Card, ChoiceCard, Field, Select, SettingRow, Switch } from "@riwaq/ui";
import { DriveTop, loadPolicy, policyInput, useMayChangeDrive } from "../components/drive-parts";
import { api, type DrivePolicy } from "../lib/api";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/drive-sharing";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  return { policy: await loadPolicy(request.signal) };
}

const DAYS = [1, 7, 14, 30, 60, 90, 180, 365];

export default function DriveSharing({ loaderData: { policy } }: Route.ComponentProps) {
  const { t } = useI18n();
  const may = useMayChangeDrive();
  const [p, setP] = useState<DrivePolicy>(policy);
  const { busy, run, failure } = useAction("inline");
  const changed = JSON.stringify(policyInput(p)) !== JSON.stringify(policyInput(policy));
  const save = () => void run(() => api.put("/drive/policy", policyInput(p)), t("drive.saved"));
  const set = (patch: Partial<DrivePolicy>) => setP({ ...p, ...patch });
  return (
    <>
      <title>{`${t("drive.tabs.sharing")} · Riwaq Admin`}</title>
      <DriveTop actions={may && <Button disabled={!changed} loading={busy} onClick={save}>{t("shell.save")}</Button>} />
      {failure}
      <div className="grid items-start gap-16 lg:grid-cols-2">
        <Card title={t("drive.who")}>
          <div className="flex flex-col gap-12">
            <ChoiceCard name="outside" icon="lock" disabled={!may} checked={!p.outsideLinks} onChange={() => set({ outsideLinks: false })} title={t("drive.invited")} hint={t("drive.invitedHint")} />
            <ChoiceCard name="outside" icon="globe" disabled={!may} checked={p.outsideLinks} onChange={() => set({ outsideLinks: true })} title={t("drive.anyone")} hint={t("drive.anyoneHint")} />
          </div>
        </Card>
        <Card title={t("drive.linkRules")}>
          <SettingRow title={t("drive.mustExpire")} hint={p.linkDays > 0 ? t("drive.expireHint", { count: p.linkDays }) : undefined}>
            <Switch label={t("drive.mustExpire")} disabled={!may} checked={p.linkDays > 0} onChange={(on) => set({ linkDays: on ? 30 : 0 })} />
          </SettingRow>
          {p.linkDays > 0 && (
            <Field className="py-16" label={t("drive.longest")}>
              <Select disabled={!may} value={String(p.linkDays)} onChange={(e) => set({ linkDays: Number(e.target.value) })}
                options={[...new Set([...DAYS, p.linkDays])].sort((a, b) => a - b).map((n) => ({ value: String(n), label: t("drive.days", { count: n }) }))} />
            </Field>
          )}
          <SettingRow title={t("drive.mustPassword")} hint={t("drive.passwordHint")}>
            <Switch label={t("drive.mustPassword")} disabled={!may} checked={p.linkPassword} onChange={(on) => set({ linkPassword: on })} />
          </SettingRow>
          <SettingRow title={t("drive.allowDownload")} hint={t("drive.downloadHint")}>
            <Switch label={t("drive.allowDownload")} disabled={!may} checked={p.linkDownload} onChange={(on) => set({ linkDownload: on })} />
          </SettingRow>
        </Card>
      </div>
    </>
  );
}
