// Breakout rooms: the hosts' dialog, assignment board and panel, and what people see in and around their room.
// The meeting's server decides who may go where; this shows its view and sends what people ask for.

import { useEffect, useState, type FormEvent } from "react";
import { useI18n } from "@riwaq/i18n";
import { AvatarStack, Button, Dialog, Field, Icon, IconButton, Menu, Select, Switch, TextInput, cx } from "@riwaq/ui";
import type { PeerView } from "../media/types";

export type BreakoutRoom = { n: number; name: string; assigned: string[]; here: string[]; help: boolean };
export type Breakouts = { open: boolean; rooms: BreakoutRoom[]; choose: boolean; canReturn: boolean; closes?: number };
export type Announcement = { key: number; name: string; text: string; room: number };
export type Plan = { rooms: { name: string; people: string[] }[]; choose: boolean; canReturn: boolean; minutes: number };

type T = ReturnType<typeof useI18n>["t"];
export const roomName = (t: T, r: { n: number; name?: string }) => r.name || t("breakout.room", { n: r.n });

/** Time left until the rooms close, as m:ss, or null when they close only when a host closes them. */
export function useTimeLeft(closes?: number) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!closes) return;
    const i = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(i);
  }, [closes]);
  if (!closes) return null;
  const s = Math.max(0, Math.round((closes - now) / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

/** Shuffles people into n rooms as evenly as possible. */
export function shuffle(ids: string[], n: number): string[][] {
  const a = [...ids];
  for (let i = a.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [a[i], a[j]] = [a[j]!, a[i]!];
  }
  const rooms: string[][] = Array.from({ length: n }, () => []);
  a.forEach((id, i) => rooms[i % n]!.push(id));
  return rooms;
}

const MINUTES = [5, 10, 15, 20, 30, 45, 60];

/** The hosts' first step: how many rooms, who goes where, for how long. */
export function CreateBreakouts({ people, onClose, onOpen, onAssign }: {
  people: PeerView[]; onClose: () => void; onOpen: (p: Plan) => void; onAssign: (count: number, minutes: number, canReturn: boolean) => void;
}) {
  const { t } = useI18n();
  // Everyone but the hosts goes to a room when they are put there automatically.
  const members = people.filter((p) => p.role !== "host" && p.role !== "cohost");
  const [count, setCount] = useState(String(Math.max(1, Math.min(10, Math.round(members.length / 4) || 1))));
  const [how, setHow] = useState<"auto" | "self" | "choose">("auto");
  const [minutes, setMinutes] = useState(15);
  const [canReturn, setCanReturn] = useState(true);
  const n = Number(count);
  const valid = Number.isInteger(n) && n >= 1 && n <= 50;
  const submit = () => {
    if (!valid) return;
    if (how === "self") return onAssign(n, minutes, canReturn);
    const rooms = how === "auto" ? shuffle(members.map((p) => p.id), n) : Array.from({ length: n }, () => []);
    onOpen({ rooms: rooms.map((people) => ({ name: "", people })), choose: how === "choose", canReturn, minutes });
  };
  const radio = (v: typeof how, label: string) => (
    <label className="flex items-center gap-12 py-8 text-body">
      <input type="radio" name="how" checked={how === v} onChange={() => setHow(v)}
        className={cx("size-20 shrink-0 appearance-none rounded-pill bg-surface outline-none focus-visible:outline-3 focus-visible:outline-lav-deep", how === v ? "border-6 border-ink" : "border-1 border-line-2")} />
      {label}
    </label>
  );
  return (
    <Dialog width={520} tone="lav" icon="split" title={t("breakout.create")} description={t("breakout.inMeeting", { count: people.length + 1 })}
      onClose={onClose} onSubmit={submit}
      footer={<><Button kind="secondary" onClick={onClose}>{t("room.cancel")}</Button><Button type="submit" disabled={!valid}>{how === "self" ? t("breakout.next") : t("breakout.createRooms")}</Button></>}>
      <div className="flex items-start gap-16">
        <Field label={t("breakout.rooms")} error={valid ? null : t("breakout.roomsInvalid")} className="w-120">
          <TextInput type="number" min={1} max={50} inputMode="numeric" value={count} onChange={(e) => setCount(e.target.value)} />
        </Field>
        {valid && members.length > 0 && <p className="pt-36 text-small text-muted">{t("breakout.perRoom", { count: Math.max(1, Math.round(members.length / n)) })}</p>}
      </div>
      <fieldset className="mt-16">
        <legend className="pb-4 text-small font-medium">{t("breakout.putPeople")}</legend>
        {radio("auto", t("breakout.auto"))}
        {radio("self", t("breakout.myself"))}
        {radio("choose", t("breakout.choose"))}
      </fieldset>
      <div className="mt-16 flex items-center justify-between gap-12 border-b border-line pb-16">
        <label htmlFor="bo-minutes" className="text-small font-medium">{t("breakout.closeAfter")}</label>
        <span className="w-160">
          <Select id="bo-minutes" value={String(minutes)} onChange={(e) => setMinutes(Number(e.target.value))}
            options={[...MINUTES.map((m) => ({ value: String(m), label: t("breakout.minutes", { count: m }) })), { value: "0", label: t("breakout.whenIClose") }]} />
        </span>
      </div>
      <div className="flex items-center justify-between gap-12 pt-16">
        <span className="text-small font-medium">{t("breakout.canReturn")}</span>
        <Switch checked={canReturn} label={t("breakout.canReturn")} onChange={setCanReturn} />
      </div>
    </Dialog>
  );
}

/** The hosts put people in rooms themselves. */
export function AssignBoard({ count, people, onCancel, onOpen }: { count: number; people: PeerView[]; onCancel: () => void; onOpen: (rooms: string[][]) => void }) {
  const { t } = useI18n();
  const [where, setWhere] = useState<Record<string, number>>({});
  const columns = [0, ...Array.from({ length: count }, (_, i) => i + 1)];
  const doShuffle = () => {
    const rooms = shuffle(people.filter((p) => p.role !== "host" && p.role !== "cohost").map((p) => p.id), count);
    const w: Record<string, number> = {};
    rooms.forEach((ids, i) => ids.forEach((id) => (w[id] = i + 1)));
    setWhere(w);
  };
  const open = () => onOpen(Array.from({ length: count }, (_, i) => people.filter((p) => where[p.id] === i + 1).map((p) => p.id)));
  return (
    <section className="absolute inset-0 z-10 flex flex-col rounded-xl bg-canvas p-16 text-text" aria-label={t("breakout.assign")}>
      <header className="flex flex-wrap items-center justify-between gap-12 pb-16">
        <h2 className="text-section">{t("breakout.assign")}</h2>
        <div className="flex items-center gap-8">
          <Button kind="ghost" onClick={onCancel}>{t("room.cancel")}</Button>
          <Button kind="ghost" icon="repeat" onClick={doShuffle}>{t("breakout.shuffle")}</Button>
          <Button onClick={open}>{t("breakout.openRooms")}</Button>
        </div>
      </header>
      <div className="grid min-h-0 flex-1 auto-rows-min grid-cols-[repeat(auto-fill,minmax(240px,1fr))] gap-12 overflow-auto">
        {columns.map((c) => {
          const here = people.filter((p) => (where[p.id] ?? 0) === c);
          return (
            <div key={c} className="rounded-lg bg-surface p-12">
              <h3 className="flex items-center justify-between pb-8 text-small font-medium">
                {c === 0 ? t("breakout.notAssigned") : roomName(t, { n: c })}<span className="text-caption text-muted">{here.length}</span>
              </h3>
              <ul className="flex flex-col gap-4">
                {here.map((p) => (
                  <li key={p.id} className="flex items-center gap-8 rounded-md bg-canvas px-4 py-6">
                    <Menu label={t("breakout.moveTo", { name: p.name })} triggerClassName="flex size-28 items-center justify-center rounded-md hover:bg-line" trigger={<Icon name="ellipsis-vertical" size={16} />}
                      items={columns.filter((o) => o !== c).map((o) => ({ label: o === 0 ? t("breakout.notAssigned") : roomName(t, { n: o }), onSelect: () => setWhere((w) => ({ ...w, [p.id]: o })) }))} />
                    <bdi className="truncate text-small">{p.name}</bdi>
                  </li>
                ))}
              </ul>
            </div>
          );
        })}
      </div>
    </section>
  );
}

/** The hosts' panel while the rooms are open. */
/** In an encrypted meeting there are no messages to rooms: the server passing them on could read them. */
export function BreakoutPanel({ bo, secret, send, onJoin }: { bo: Breakouts; secret: boolean; send: (m: object) => void; onJoin: (n: number) => void }) {
  const { t } = useI18n();
  const [to, setTo] = useState<number | null>(null); // a room the host writes to
  const [text, setText] = useState("");
  const say = (e: FormEvent, room: number) => {
    e.preventDefault();
    if (!text.trim()) return;
    send({ t: "breakout_say", text: text.trim(), value: room ? String(room) : "" });
    setText("");
    setTo(null);
  };
  return (
    <div className="flex h-full flex-col gap-12">
      <ul className="flex min-h-0 flex-1 flex-col gap-12 overflow-auto">
        {bo.rooms.map((r) => (
          <li key={r.n} className="rounded-lg border-1 border-line p-16">
            <div className="flex items-center justify-between gap-8">
              <h3 className="text-small font-medium"><bdi>{roomName(t, r)}</bdi></h3>
              {r.help
                ? <span className="flex items-center gap-6 rounded-pill bg-warn-bg px-10 py-2 text-caption"><span className="size-6 rounded-pill bg-warn-dot" aria-hidden />{t("breakout.asksHelp")}</span>
                : <span className="text-caption text-muted">{t("breakout.people", { count: r.here.length })}</span>}
            </div>
            {r.here.length > 0 && <div className="pt-8"><AvatarStack people={r.here.map((name) => ({ name }))} /></div>}
            {to === r.n ? (
              <form onSubmit={(e) => say(e, r.n)} className="flex gap-8 pt-12">
                <TextInput autoFocus maxLength={2000} value={text} onChange={(e) => setText(e.target.value)} aria-label={t("breakout.messageRoom", { room: roomName(t, r) })} placeholder={t("breakout.messageRoom", { room: roomName(t, r) })} />
                <IconButton icon="send" label={t("collab.send")} type="submit" />
              </form>
            ) : (
              <div className="flex gap-8 pt-12">
                <Button kind="secondary" onClick={() => onJoin(r.n)}>{t("breakout.join")}</Button>
                {!secret && <Button kind="ghost" onClick={() => { setTo(r.n); setText(""); }}>{t("breakout.message")}</Button>}
              </div>
            )}
          </li>
        ))}
      </ul>
      {!secret && <form onSubmit={(e) => say(e, 0)} className="relative">
        <Icon name="megaphone" size={16} className="pointer-events-none absolute start-12 top-14 text-muted" />
        <TextInput className="ps-36" maxLength={2000} value={to === null ? text : ""} onChange={(e) => { setTo(null); setText(e.target.value); }}
          aria-label={t("breakout.messageAll")} placeholder={t("breakout.messageAll")} />
      </form>}
      <div className="flex gap-8">
        {bo.closes && <Button kind="secondary" icon="plus" className="flex-1" onClick={() => send({ t: "breakout_time", value: "5" })}>{t("breakout.addTime")}</Button>}
        <Button kind="danger" className="flex-1" onClick={() => send({ t: "breakout_close" })}>{t("breakout.close")}</Button>
      </div>
    </div>
  );
}

/** Top of the stage: the rooms are open, and how long for. */
export function BreakoutPill({ label, closes }: { label: string; closes?: number }) {
  const { t } = useI18n();
  const left = useTimeLeft(closes);
  return (
    <span className="flex items-center gap-6 rounded-pill bg-lav px-12 py-4 text-small text-text">
      <Icon name="split" size={16} />
      <bdi>{label}</bdi>{left && <> · <span dir="ltr">{t("breakout.left", { time: left })}</span></>}
    </span>
  );
}

/** In a breakout room: where one is, asking for help, going back. */
export function InBreakout({ name, mayReturn, onHelp, onBack }: { name: string; mayReturn: boolean; onHelp: () => void; onBack: () => void }) {
  const { t } = useI18n();
  return (
    <div className="flex flex-wrap items-center gap-8 rounded-pill bg-surface py-6 ps-16 pe-6 text-small text-text shadow-popover">
      <span>{t("breakout.youAreIn", { room: name })}</span>
      <Button kind="secondary" icon="hand-helping" onClick={onHelp}>{t("breakout.askHelp")}</Button>
      {mayReturn && <Button icon="door-open" onClick={onBack}>{t("breakout.back")}</Button>}
    </div>
  );
}

/** In the main room while the rooms are open: one's own room, or the rooms to choose from. */
export function RoomsOpen({ bo, mine, onJoin }: { bo: Breakouts; mine: number; onJoin: (n: number) => void }) {
  const { t } = useI18n();
  const own = bo.rooms.find((r) => r.n === mine);
  return (
    <div className="flex flex-wrap items-center gap-8 rounded-pill bg-surface py-6 ps-16 pe-6 text-small text-text shadow-popover">
      <span>{own ? t("breakout.yours", { room: roomName(t, own) }) : t("breakout.areOpen")}</span>
      {own ? <Button onClick={() => onJoin(own.n)}>{t("breakout.join")}</Button>
        : <Menu label={t("breakout.chooseRoom")} triggerClassName="flex h-36 items-center gap-6 rounded-pill bg-ink px-16 text-on-dark"
            trigger={<>{t("breakout.chooseRoom")}<Icon name="chevron-down" size={16} /></>}
            items={bo.rooms.map((r) => ({ label: `${roomName(t, r)} · ${t("breakout.people", { count: r.here.length })}`, onSelect: () => onJoin(r.n) }))} />}
    </div>
  );
}

/** A host's message to the rooms. */
export function AnnouncementCard({ a, onClose }: { a: Announcement; onClose: () => void }) {
  const { t } = useI18n();
  useEffect(() => {
    const i = setTimeout(onClose, 20_000);
    return () => clearTimeout(i);
  }, [a.key, onClose]);
  return (
    <div role="status" className="flex w-[min(520px,calc(100vw-32px))] items-start gap-12 rounded-lg bg-surface p-16 text-text shadow-popover">
      <Icon name="megaphone" size={20} className="mt-2 shrink-0 text-violet" />
      <div className="min-w-0 flex-1">
        <p className="text-caption text-muted">{t(a.room ? "breakout.fromToRoom" : "breakout.fromToAll", { name: a.name })}</p>
        <p className="text-small break-words"><bdi>{a.text}</bdi></p>
      </div>
      <IconButton icon="x" kind="ghost" label={t("breakout.dismiss")} onClick={onClose} />
    </div>
  );
}
