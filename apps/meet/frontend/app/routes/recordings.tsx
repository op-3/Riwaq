import emptyArt from "@riwaq/assets/illustrations/empty-list.svg";
import { useEffect, useState } from "react";
import { useLoaderData, useRevalidator } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Badge, Button, ButtonLink, Dialog, Icon, IconButton, Segmented, StateMessage, Table, useToast, type Tone } from "@riwaq/ui";
import { api, type Recording } from "../lib/api";
import { longDay } from "../lib/time";
import { duration } from "./history";

export async function clientLoader() {
  return { items: (await api.get<{ items: Recording[] }>("/recordings")).items };
}

const TONE: Record<Recording["state"], Tone> = { starting: "info", recording: "bad", processing: "info", completed: "ok", failed: "bad", unavailable: "neutral" };

/** The state as a badge; one on its way shows a spinner instead. */
export function RecordingState({ r }: { r: Recording }) {
  const { t } = useI18n();
  if (r.state === "processing" || r.state === "starting")
    return <span className="flex items-center gap-6 text-small text-muted"><Icon name="loader-circle" size={16} className="animate-spin text-violet" />{t(`recs.state_${r.state}`)}</span>;
  return <Badge tone={TONE[r.state]}>{t(`recs.state_${r.state}`)}</Badge>;
}

export const reasonText = (t: (k: string) => string, reason?: string) => {
  const k = `recs.reason_${reason}`;
  return reason && t(k) !== k ? t(k) : t("recs.reason_other");
};

export default function Recordings() {
  const { items } = useLoaderData<typeof clientLoader>();
  const { t, lang, format } = useI18n();
  const toast = useToast();
  const { revalidate } = useRevalidator();
  const [show, setShow] = useState<"all" | "mine" | "shared">("all");
  const [details, setDetails] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<Recording | null>(null);
  const [busy, setBusy] = useState(false);

  // While one is on its way to Drive, the list follows it.
  const moving = items.some((r) => r.state === "starting" || r.state === "recording" || r.state === "processing");
  useEffect(() => {
    if (!moving) return;
    const i = setInterval(revalidate, 5000);
    return () => clearInterval(i);
  }, [moving, revalidate]);

  const rows = items.filter((r) => show === "all" || (show === "mine") === r.mine);
  const failed = items.find((r) => r.id === details);
  const fail = () => toast({ tone: "bad", text: t("errors.other") });
  const retry = async (r: Recording) => {
    setBusy(true);
    try {
      await api.post(`/recordings/${r.id}/retry`);
      setDetails(null);
      toast({ tone: "info", text: t("recs.retrying") });
      revalidate();
    } catch { fail(); } finally { setBusy(false); }
  };
  const remove = async () => {
    setBusy(true);
    try {
      await api.delete(`/recordings/${deleting!.id}`);
      setDeleting(null);
      toast({ tone: "ok", text: t("recs.deleted") });
      revalidate();
    } catch { fail(); } finally { setBusy(false); }
  };

  return (
    <div className="mx-auto flex max-w-[1104px] flex-col gap-16">
      <header>
        <h1 className="text-page">{t("recs.title")}</h1>
        <p className="mt-6 text-small text-muted">{t("recs.hint")}</p>
      </header>
      {items.length === 0 ? (
        <StateMessage art={emptyArt} title={t("recs.none")}>{t("recs.noneHint")}</StateMessage>
      ) : (
        <>
          <div className="self-start">
            <Segmented label={t("recs.filter")} value={show} onChange={setShow}
              options={[{ value: "all", label: t("recs.all") }, { value: "mine", label: t("recs.mine") }, { value: "shared", label: t("recs.shared") }]} />
          </div>
          <Table label={t("recs.title")} rows={rows} rowKey={(r) => r.id}
            empty={<p className="p-24 text-center text-small text-muted">{t(show === "mine" ? "recs.noneMine" : "recs.noneShared")}</p>}
            columns={[
              { key: "meeting", header: t("recs.meeting"), cell: (r) => (
                <span className="block min-w-0">
                  <bdi className="block truncate text-small font-medium">{r.title}</bdi>
                  {(r.part > 1 || !r.mine) && <span className="block truncate text-caption text-muted">
                    {r.part > 1 && t("recs.part", { n: r.part })}{r.part > 1 && !r.mine && " · "}{!r.mine && <bdi>{t("recs.by", { name: r.owner })}</bdi>}
                  </span>}
                </span>
              ) },
              { key: "date", header: t("recs.date"), cell: (r) => <bdi className="text-small">{longDay(lang, new Date(r.startedAt))}</bdi>, secondary: true },
              { key: "length", header: t("recs.length"), cell: (r) => <span className="text-small">{r.durationMs ? duration(t, r.durationMs / 1000) : "—"}</span>, secondary: true },
              { key: "size", header: t("recs.size"), cell: (r) => <span className="text-small">{r.size && r.state === "completed" ? format.bytes(r.size) : "—"}</span>, secondary: true },
              { key: "state", header: t("recs.state"), cell: (r) => <RecordingState r={r} /> },
              { key: "actions", header: <span className="sr-only">{t("recs.actions")}</span>, className: "text-end", cell: (r) => (
                <span className="flex items-center justify-end gap-8">
                  {r.open && <ButtonLink kind="secondary" icon="external-link" to={r.open} external>{t("recs.open")}</ButtonLink>}
                  {(r.state === "failed" || r.state === "unavailable") && r.reason && (
                    <Button kind="ghost" onClick={() => setDetails(details === r.id ? null : r.id)} aria-expanded={details === r.id}>{t(details === r.id ? "recs.hideDetails" : "recs.details")}</Button>
                  )}
                  {r.mine && r.state !== "starting" && r.state !== "recording" && (
                    <IconButton kind="ghost" icon="trash-2" label={t("recs.delete")} onClick={() => setDeleting(r)} />
                  )}
                </span>
              ) },
            ]} />
          {failed && (
            <div role="status" className="flex items-start gap-12 rounded-lg bg-bad-bg px-20 py-16 text-small text-bad">
              <Icon name="circle-alert" size={18} />
              <div className="min-w-0 flex-1">
                <p className="font-medium">{t(failed.state === "failed" ? "recs.failedTitle" : "recs.state_unavailable")}</p>
                <p className="mt-4 text-text"><bdi>{failed.title}</bdi>, <bdi>{longDay(lang, new Date(failed.startedAt))}</bdi>: {reasonText(t, failed.reason)}
                  {failed.retry && <> {t("recs.keptFile")}</>}</p>
              </div>
              {failed.retry && <Button kind="secondary" icon="refresh-cw" loading={busy} onClick={() => void retry(failed)}>{t("recs.retry")}</Button>}
            </div>
          )}
        </>
      )}
      {deleting && (
        <Dialog width={440} tone="bad" icon="trash-2" title={t("recs.deleteTitle")} description={t("recs.deleteHint")} onClose={() => setDeleting(null)} onSubmit={() => void remove()}
          footer={<><Button kind="secondary" onClick={() => setDeleting(null)}>{t("room.cancel")}</Button><Button type="submit" kind="danger" loading={busy}>{t("recs.delete")}</Button></>} />
      )}
    </div>
  );
}
