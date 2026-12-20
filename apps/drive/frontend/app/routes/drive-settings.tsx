import { useState } from "react";
import { useNavigate, useRevalidator, useRouteError, useRouteLoaderData } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Card, DataList, Dialog, TextInput, useToast } from "@riwaq/ui";
import { Problem } from "../components/problem";
import { useFail } from "../components/share";
import { api, type Drive } from "../lib/api";
import { DriveDialog } from "./drives";

/** A Shared Drive's name, description and storage limit, and deleting it once it is empty. For those who manage it. */
export default function DriveSettings() {
  const { t, format } = useI18n();
  const d = useRouteLoaderData("routes/drive") as Drive;
  const { revalidate } = useRevalidator();
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  return (
    <div className="flex flex-col gap-16">
      <Card title={t("drives.settings")} action={<Button kind="secondary" icon="pencil" onClick={() => setEditing(true)}>{t("drives.change")}</Button>}>
        <DataList rows={[
          [t("dialogs.name"), <bdi key="n">{d.name}</bdi>],
          [t("drives.description"), d.description ? <bdi key="d">{d.description}</bdi> : t("drives.noDescription")],
          [t("drives.quota"), d.quotaBytes ? format.bytes(d.quotaBytes) : t("drives.noQuota")],
          [t("drives.created"), `${format.date(d.createdAt)}${d.createdBy.name ? ` \u00b7 ${d.createdBy.name}` : ""}`],
        ]} />
      </Card>
      <Card title={t("drives.deleteTitle")}>
        <p className="text-small text-muted">{t("drives.deleteHint")}</p>
        <div className="mt-12"><Button kind="danger" icon="trash-2" onClick={() => setDeleting(true)}>{t("drives.delete")}</Button></div>
      </Card>
      {editing && <DriveDialog drive={d} onClose={() => setEditing(false)} onSaved={() => revalidate()} />}
      {deleting && <DeleteDrive d={d} onClose={() => setDeleting(false)} />}
    </div>
  );
}

function DeleteDrive({ d, onClose }: { d: Drive; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const fail = useFail();
  const navigate = useNavigate();
  const [typed, setTyped] = useState("");
  const [notEmpty, setNotEmpty] = useState(false);
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    try {
      await api.delete(`/drives/${d.id}`);
      toast({ text: t("drives.deleted", { name: d.name }) });
      navigate("/drives");
    } catch (err) {
      if (err instanceof ApiError && (err.code === "not_empty" || err.code === "uploads_running")) setNotEmpty(true);
      else fail(err);
    } finally { setBusy(false); }
  };
  return (
    <Dialog tone="bad" icon="trash-2" width={480} title={t("drives.deleteConfirm", { name: d.name })} description={t("drives.deleteConfirmHint")} onClose={onClose} onSubmit={() => void run()}
      footer={<><Button kind="secondary" onClick={onClose}>{t("dialogs.cancel")}</Button><Button type="submit" kind="danger" loading={busy} disabled={typed.trim() !== d.name.trim()}>{t("drives.delete")}</Button></>}>
      {notEmpty && <Alert tone="bad" title={t("drives.notEmpty")}>{t("drives.notEmptyHint")}</Alert>}
      <label className="flex flex-col gap-6 text-small text-muted">{t("drives.typeName", { name: d.name })}<TextInput value={typed} onChange={(e) => setTyped(e.target.value)} /></label>
    </Dialog>
  );
}

export function ErrorBoundary() {
  return <Problem error={useRouteError()} />;
}
