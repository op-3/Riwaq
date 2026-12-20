import { useI18n } from "@riwaq/i18n";
import { Badge, Button, Checkbox, Dialog, Field, TextInput, useToast } from "@riwaq/ui";
import type { WebhookLast } from "../lib/api";

/** What the last post came to: the status the other side answered with, or why none came. */
export function Outcome({ state, status, error }: { state: WebhookLast["state"]; status: number | null; error: string }) {
  const { t } = useI18n();
  if (state === "sent") return <Badge tone="ok">{String(status)}</Badge>;
  const label = error === "hook_status" ? String(status) : t(`hooks.errors.${error}`);
  return <Badge tone={state === "failed" ? "bad" : "warn"}>{label}</Badge>;
}

export function EventBoxes({ all, value, onChange, disabled }: { all: string[]; value: string[]; onChange: (v: string[]) => void; disabled?: boolean }) {
  const { t } = useI18n();
  return (
    <div className="flex flex-col gap-14">
      {all.map((e) => (
        <Checkbox key={e} label={t(`hooks.events.${e.replace(".", "_")}`)} disabled={disabled} checked={value.includes(e)}
          onChange={(on) => onChange(on ? [...value, e] : value.filter((x) => x !== e))} />
      ))}
    </div>
  );
}

export function WebhookFields({ name, url, setName, setUrl, fieldError, touch, disabled }: {
  name: string; url: string; setName: (v: string) => void; setUrl: (v: string) => void; fieldError: (f: string) => string | null; touch: (f: string) => void; disabled?: boolean;
}) {
  const { t } = useI18n();
  return (
    <>
      <Field label={t("hooks.name")} hint={t("hooks.nameHint")} error={fieldError("name")}>
        <TextInput required maxLength={80} disabled={disabled} value={name} onChange={(e) => { setName(e.target.value); touch("name"); }} />
      </Field>
      <Field label={t("hooks.address")} hint={t("hooks.addressHint")} error={fieldError("url")}>
        <TextInput ltr required type="url" maxLength={500} placeholder="https://" disabled={disabled} value={url} onChange={(e) => { setUrl(e.target.value); touch("url"); }} />
      </Field>
    </>
  );
}

/** The signing secret, on its own, with a way to copy it. */
export function SecretDialog({ secret, fresh, onClose }: { secret: string; fresh: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const copy = async () => {
    try { await navigator.clipboard.writeText(secret); toast({ text: t("idp.copied") }); } catch { toast({ tone: "bad", text: t("idp.copyFailed") }); }
  };
  return (
    <Dialog icon="key-round" width={560} title={t("hooks.secret")} description={t(fresh ? "hooks.secretNew" : "hooks.secretHint")} onClose={onClose}
      footer={<Button onClick={onClose}>{t("hooks.done")}</Button>}>
      <div className="flex items-center gap-12 rounded-md bg-canvas p-8 ps-16">
        <code dir="ltr" aria-label={t("hooks.secret")} className="min-w-0 flex-1 break-all text-small">{secret}</code>
        <Button icon="copy" onClick={() => void copy()}>{t("keys.copy")}</Button>
      </div>
      <p className="mt-16 text-small text-muted">{t("hooks.verify")}</p>
    </Dialog>
  );
}
