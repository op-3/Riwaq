import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Card, ChoiceCard, Field, Select, SettingRow, Switch, TextInput, cx } from "@riwaq/ui";
import { Stale } from "../components/monitoring-parts";
import { loadUpdates, UpdatesNotices, UpdatesTop, useUpdatesMay } from "../components/updates-parts";
import { api, type UpdateSettings } from "../lib/api";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/updates-settings";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return loadUpdates(request.signal);
}

const DAYS = [0, 1, 2, 3, 4, 5, 6] as const;

export default function UpdatesSettingsPage({ loaderData: { data: v, stale } }: Route.ComponentProps) {
  const { t } = useI18n();
  const may = useUpdatesMay()("change");
  const [s, setS] = useState<UpdateSettings>(v.settings);
  const { busy, run, fieldError } = useAction();
  const set = <K extends keyof UpdateSettings>(k: K, value: UpdateSettings[K]) => setS((p) => ({ ...p, [k]: value }));
  const changed = JSON.stringify(s) !== JSON.stringify(v.settings);
  const end = (() => { const [h, m] = s.windowAt.split(":").map(Number); const e = ((h ?? 0) + s.windowHours) % 24; return `${String(e).padStart(2, "0")}:${String(m ?? 0).padStart(2, "0")}`; })();
  return (
    <>
      <title>{`${t("updates.tabs.settings")} · Riwaq Admin`}</title>
      <UpdatesTop actions={may && <Button disabled={!changed} loading={busy} onClick={() => void run(() => api.put("/updates/settings", s), t("updates.saved"))}>{t("shell.save")}</Button>} />
      <Stale stale={stale} />
      <div className="flex flex-col gap-16">
        <UpdatesNotices v={v} />
        <div className="grid items-start gap-16 lg:grid-cols-2">
          <Card title={t("updates.channel")}>
            <fieldset disabled={!may} className="flex flex-col gap-12">
              <legend className="sr-only">{t("updates.channel")}</legend>
              <ChoiceCard name="channel" icon="shield-check" checked={s.channel === "stable"} onChange={() => set("channel", "stable")} title={t("updates.channels.stable")} hint={t("updates.stableHint")} />
              <ChoiceCard name="channel" icon="git-branch" checked={s.channel === "candidate"} onChange={() => set("channel", "candidate")} title={t("updates.channels.candidate")} hint={t("updates.candidateHint")} />
            </fieldset>
          </Card>
          <Card title={t("updates.automaticTitle")}>
            <SettingRow title={t("updates.automatic")} hint={t("updates.automaticHint")}>
              <Switch label={t("updates.automatic")} checked={s.automatic} disabled={!may} onChange={(on) => set("automatic", on)} />
            </SettingRow>
            <SettingRow title={t("updates.backupFirst")} hint={t("updates.backupFirstHint")} />
          </Card>
        </div>
        <Card title={t("updates.window")}>
          <div role="radiogroup" aria-label={t("updates.windowDay")} className="grid grid-cols-4 gap-10 md:grid-cols-8">
            {[...DAYS, 7].map((d) => (
              <button key={d} type="button" role="radio" aria-checked={s.windowDay === d} disabled={!may} onClick={() => set("windowDay", d)}
                className={cx("flex min-h-64 flex-col items-center justify-center rounded-md text-small", s.windowDay === d ? "bg-ink text-on-dark" : "bg-canvas text-muted hover:text-text")}>
                <span className="font-medium">{t(`updates.days.${d}`)}</span>
                {s.windowDay === d && <span dir="ltr" className="text-caption">{s.windowAt}–{end}</span>}
              </button>
            ))}
          </div>
          <div className="mt-16 flex flex-wrap gap-16">
            <Field label={t("updates.windowAt")} error={fieldError("windowAt")}>
              <TextInput type="time" ltr disabled={!may} value={s.windowAt} onChange={(e) => set("windowAt", e.target.value)} />
            </Field>
            <Field label={t("updates.windowHours")} error={fieldError("windowHours")}>
              <Select disabled={!may} value={String(s.windowHours)} onChange={(e) => set("windowHours", Number(e.target.value))}
                options={Array.from({ length: 12 }, (_, i) => ({ value: String(i + 1), label: t("updates.hours", { count: i + 1 }) }))} />
            </Field>
          </div>
          <p className="mt-12 text-small text-muted">{t("updates.windowHint")}</p>
        </Card>
      </div>
    </>
  );
}
