import teamFiles from "@riwaq/assets/illustrations/team-files.svg";
import shared from "@riwaq/assets/brand/folders/folder-shared.svg";
import { useEffect, useState } from "react";
import { Link, useLoaderData, useNavigate, useRouteError } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Button, Dialog, Field, Progress, StateMessage, TextArea, TextInput } from "@riwaq/ui";
import { Problem } from "../components/problem";
import { SharedSwitch } from "../components/shell";
import { useFail } from "../components/share";
import { api, type Drive } from "../lib/api";

export async function clientLoader() {
  return (await api.get<{ items: Drive[] }>("/drives")).items;
}

/** The Shared Drives the person is a member of. Anyone with Drive may make one, and manages it. */
export default function Drives() {
  const { t, format } = useI18n();
  const drives = useLoaderData<typeof clientLoader>();
  const [creating, setCreating] = useState(false);
  useEffect(() => { document.title = `${t("nav.drives")} \u00b7 ${t("brand.drive")}`; }, [t]);
  const create = <Button icon="plus" onClick={() => setCreating(true)}>{t("drives.new")}</Button>;
  return (
    <>
      <SharedSwitch />
      <div className="mb-24 flex flex-wrap items-center justify-between gap-12"><h1 className="text-page">{t("nav.drives")}</h1>{drives.length > 0 && create}</div>
      {drives.length === 0 ? (
        <div className="rounded-2xl bg-surface"><StateMessage art={teamFiles} title={t("drives.none")} actions={create}>{t("drives.noneHint")}</StateMessage></div>
      ) : (
        <ul className="grid gap-16 md:grid-cols-2 lg:grid-cols-3">
          {drives.map((d) => (
            <li key={d.id}>
              <Link to={`/drives/${d.id}`} className="flex h-full flex-col gap-12 rounded-2xl bg-surface p-24 hover:bg-lav-soft">
                <img src={shared} alt="" width={56} height={46} />
                <div className="min-w-0"><h2 dir="auto" className="truncate text-section">{d.name}</h2><p dir="auto" className="truncate text-small text-muted">{d.description || t(`roles.${d.role}`)}</p></div>
                {d.quotaBytes ? <Progress value={Math.min(1, d.usedBytes / d.quotaBytes)} label={t("drives.used")} /> : null}
                <p className="mt-auto flex flex-wrap justify-between gap-8 text-small text-muted">
                  <span>{t("share.members", { count: d.members, n: format.number(d.members) })}</span>
                  <span>{d.quotaBytes ? t("storage.usedOf", { used: format.bytes(d.usedBytes), quota: format.bytes(d.quotaBytes) }) : t("storage.used", { used: format.bytes(d.usedBytes) })}</span>
                </p>
              </Link>
            </li>
          ))}
        </ul>
      )}
      {creating && <DriveDialog onClose={() => setCreating(false)} />}
    </>
  );
}

/** Make a Shared Drive, or change one's name, description and storage limit. */
export function DriveDialog({ drive, onClose, onSaved }: { drive?: Drive; onClose: () => void; onSaved?: (d: Drive) => void }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const fail = useFail();
  const [name, setName] = useState(drive?.name ?? "");
  const [description, setDescription] = useState(drive?.description ?? "");
  const [quota, setQuota] = useState(drive?.quotaBytes ? String(drive.quotaBytes / 1024 ** 3) : "");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    setBusy(true);
    setErrors({});
    const body = { name, description, quotaBytes: quota ? Math.round(Number(quota) * 1024 ** 3) : null };
    try {
      if (drive) onSaved?.(await api.patch<Drive>(`/drives/${drive.id}`, body));
      else navigate(`/drives/${(await api.post<Drive>("/drives", body)).id}`);
      onClose();
    } catch (err) {
      if (err instanceof ApiError && err.problem.fields) setErrors(err.problem.fields);
      else fail(err);
    } finally { setBusy(false); }
  };
  return (
    <Dialog width={520} title={drive ? t("drives.settings") : t("drives.new")} description={drive ? undefined : t("drives.newHint")} onClose={onClose} onSubmit={() => void submit()}
      footer={<><Button kind="secondary" onClick={onClose}>{t("dialogs.cancel")}</Button><Button type="submit" loading={busy} disabled={!name.trim()}>{drive ? t("share.save") : t("dialogs.create")}</Button></>}>
      <Field label={t("dialogs.name")} error={errors.name && t("drives.nameRequired")}><TextInput autoFocus value={name} maxLength={120} onChange={(e) => setName(e.target.value)} /></Field>
      <Field label={t("drives.description")} error={errors.description && t("drives.descriptionLong")}><TextArea rows={3} value={description} maxLength={500} onChange={(e) => setDescription(e.target.value)} /></Field>
      <Field label={t("drives.quota")} hint={t("drives.quotaHint")} error={errors.quotaBytes && t("drives.quotaInvalid")}>
        <TextInput type="number" ltr min={0.1} step="any" inputMode="decimal" value={quota} onChange={(e) => setQuota(e.target.value)} />
      </Field>
    </Dialog>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
