import { useState } from "react";
import { Link, useRevalidator } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Badge, Button, Icon, cx, useToast } from "@riwaq/ui";
import { api, type Occurrence } from "../lib/api";
import { clock, shortDay } from "../lib/time";
import { failure } from "./problem";

/** An invitation the person has not answered: they still can. */
export const unanswered = (o: Occurrence) => o.you === "member" && (!o.response || o.response === "none");

/** Accept or decline an invitation; the page reloads its lists after. */
export function useRespond() {
  const { t } = useI18n();
  const toast = useToast();
  const { revalidate } = useRevalidator();
  const [busy, setBusy] = useState("");
  const respond = async (o: Occurrence, response: "yes" | "no") => {
    setBusy(o.meetingId + response);
    try {
      await api.post(`/meetings/${o.meetingId}/respond`, { response });
      await revalidate();
    } catch (err) {
      toast({ tone: "bad", text: failure(t, err) });
    } finally {
      setBusy("");
    }
  };
  return { busy, respond };
}

/** One meeting in a list: its time, title and who, and Join, or the answer to an invitation. */
export function MeetingRow({ o, showDay, invitation }: { o: Occurrence; showDay?: boolean; invitation?: ReturnType<typeof useRespond> }) {
  const { t, lang, format } = useI18n();
  const start = new Date(o.start);
  const minutes = Math.round((new Date(o.end).getTime() - start.getTime()) / 60000);
  const who = o.you === "organizer" ? t("meeting.youOrganize") : invitation ? t("meeting.from", { name: o.organizerName }) : o.organizerName;
  const parts = o.live
    ? [t("meeting.startedAgo", { ago: format.ago(o.live.since) }), who, t("meeting.people", { count: o.live.people })]
    : [showDay ? shortDay(lang, start) : null, who, t("meeting.people", { count: o.people })];
  const answering = invitation && unanswered(o) && !o.live;
  return (
    <article className={cx("flex items-center gap-16 rounded-lg bg-surface px-20 py-14", o.live && "ring-2 ring-inset ring-lav-deep")}>
      <div className="w-64 shrink-0 border-e border-line pe-12 text-center">
        {o.live ? <span className="text-body font-medium text-violet">{t("meeting.now")}</span> : (
          <><div className="text-body font-medium" dir="ltr">{clock(lang, start)}</div><div className="text-caption text-muted">{t("meeting.min", { count: minutes })}</div></>
        )}
      </div>
      <Link to={`/meetings/${o.meetingId}${o.series ? `?occurrence=${encodeURIComponent(o.original)}` : ""}`} className="min-w-0 flex-1 hover:underline">
        <h3 className="flex items-center gap-8 text-body font-medium">
          <bdi className="truncate">{o.title}</bdi>
          {o.series && <Icon name="repeat" size={16} label={t("meeting.every")} />}
          {o.e2ee && <Icon name="lock" size={14} label={t("meeting.encrypted")} />}
          {answering && <Badge tone="info">{t("meeting.invitation")}</Badge>}
        </h3>
        <p className="truncate text-small text-muted">{parts.filter(Boolean).map((p, i) => <span key={i}>{i > 0 && " · "}<bdi>{p}</bdi></span>)}</p>
      </Link>
      {answering ? (
        <div className="flex shrink-0 gap-8">
          <Button kind="ghost" loading={invitation.busy === o.meetingId + "no"} disabled={!!invitation.busy} onClick={() => void invitation.respond(o, "no")}>{t("meeting.decline")}</Button>
          <Button kind="secondary" loading={invitation.busy === o.meetingId + "yes"} disabled={!!invitation.busy} onClick={() => void invitation.respond(o, "yes")}>{t("meeting.accept")}</Button>
        </div>
      ) : (
        <Link to={`/${o.code}`} className={cx("inline-flex h-38 shrink-0 items-center gap-8 rounded-pill px-16 text-small font-medium",
          o.live ? "bg-ink text-on-dark hover:bg-ink-2" : "bg-surface ring-1 ring-inset ring-line-2 hover:bg-subtle")}>
          {o.live && <Icon name="video" size={16} />}{t("meeting.join")}
        </Link>
      )}
    </article>
  );
}
