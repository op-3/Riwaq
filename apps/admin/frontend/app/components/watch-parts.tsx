import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, DataList, Dialog, Field, TextArea } from "@riwaq/ui";
import { api } from "../lib/api";
import type { Watch } from "../lib/meet";
import { useAction } from "../lib/use-action";
import { useMinutes } from "./meet-parts";

type Run = ReturnType<typeof useAction>["run"];

/** Opens the meeting to watch in its own tab. The tab opens with the click: a browser blocks one that comes later. */
export async function startWatching(id: string, run: Run, done: string) {
  const tab = window.open("", "_blank");
  if (tab) tab.opener = null;
  const ok = await run(async () => {
    const { url } = await api.post<{ url: string }>(`/meet/watches/${id}/start`);
    if (tab) tab.location.replace(url); else window.location.assign(url);
  }, done);
  if (!ok) tab?.close();
}

/** Where one's own request stands, with the next step. */
export function WatchActions({ watch: w, busy, onStart, onStop }: { watch: Watch; busy: boolean; onStart: () => void; onStop: () => void }) {
  const { t, format } = useI18n();
  const until = w.until ? format.time(w.until) : "";
  if (w.state === "requested") return <Alert title={t("meet.sup.waiting")} action={<Button kind="secondary" loading={busy} onClick={onStop}>{t("meet.sup.cancel")}</Button>}>{t("meet.sup.waitingHint", { until })}</Alert>;
  if (w.state === "approved") return <Alert tone="ok" title={t("meet.sup.approved", { name: w.decidedName })} action={<><Button kind="secondary" disabled={busy} onClick={onStop}>{t("meet.sup.cancel")}</Button><Button icon="eye" loading={busy} onClick={onStart}>{t("meet.sup.start")}</Button></>}>{t("meet.sup.approvedHint", { until })}</Alert>;
  return <Alert tone="warn" title={t("meet.sup.youWatch")} action={<Button kind="secondary" loading={busy} onClick={onStop}>{t("meet.sup.stop")}</Button>}>{t("meet.sup.youWatchHint", { until })}</Alert>;
}

/** The second supervisor's decision. */
export function Decide({ watch: w, people, onClose }: { watch: Watch; people?: number; onClose: () => void }) {
  const { t, format } = useI18n();
  const minutes = useMinutes();
  const { busy, run, failure } = useAction("inline");
  const [why, setWhy] = useState(""), [deny, setDeny] = useState(false);
  const send = (approve: boolean) => void run(() => api.post(`/meet/watches/${w.id}/decision`, { approve, why }), t(approve ? "meet.sup.didApprove" : "meet.sup.didDeny")).then((ok) => ok && onClose());
  return (
    <Dialog icon="eye" title={t("meet.sup.asks", { name: w.requestedName, title: w.title })} description={people === undefined ? t("meet.sup.decideHint") : t("meet.sup.decideHintN", { count: people })} onClose={onClose} onSubmit={() => send(!deny)}
      footer={deny
        ? <><Button kind="ghost" onClick={() => setDeny(false)}>{t("meet.back")}</Button><Button kind="danger" type="submit" loading={busy}>{t("meet.sup.deny")}</Button></>
        : <><Button kind="ghost" onClick={() => setDeny(true)}>{t("meet.sup.deny")}</Button><Button type="submit" loading={busy}>{t("meet.sup.approve")}</Button></>}>
      {failure}
      <DataList rows={[[t("meet.sup.reason"), <bdi key="r">{w.reason}</bdi>], [t("meet.sup.length"), t("meet.sup.upTo", { time: minutes(w.minutes) })], [t("meet.sup.endsAt"), w.until ? format.time(w.until) : "–"]]} />
      {deny && <Field label={t("meet.sup.why")}><TextArea autoFocus rows={2} maxLength={500} value={why} onChange={(e) => setWhy(e.target.value)} /></Field>}
      <p className="text-caption text-muted">{t("meet.sup.decisionLogged")}</p>
    </Dialog>
  );
}
