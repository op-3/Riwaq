// What the meeting's people do together: chat, reactions, hands, polls, and the hosts' controls over them. The
// server keeps the state and enforces the rules; this keeps a copy from its messages and sends what people do.

import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { useI18n } from "@riwaq/i18n";
import { Button, Checkbox, Icon, IconButton, Switch, TextInput, cx } from "@riwaq/ui";
import type { PeerView, ServerMessage } from "../media/types";
import { clock } from "../lib/time";

export type Rules = { share: "everyone" | "hosts"; chat: "everyone" | "hosts" | "off"; reactions: boolean; unmute: boolean };
export type ChatLine = { id: number; from: string; name: string; text: string; at: number; unreadable?: boolean };
export type Poll = {
  id: number; question: string; options: string[]; multiple: boolean; anonymous: boolean; open: boolean; shared: boolean;
  answered: number; counts?: number[]; voters?: (string[] | null)[]; mine?: number[];
};
type Floating = { key: number; name: string; what: string };

export const REACTIONS: Record<string, string> = { thumbs_up: "👍", clap: "👏", laugh: "😂", heart: "❤️", celebrate: "🎉", surprised: "😮" };

const DEFAULT_RULES: Rules = { share: "everyone", chat: "everyone", reactions: true, unmute: true };

/** The meeting's shared state, kept from the server's messages. `handle` returns true for the messages it took. */
export function useCollab(names: (id: string) => string) {
  const [rules, setRules] = useState<Rules>(DEFAULT_RULES);
  const [chat, setChat] = useState<ChatLine[]>([]);
  const [polls, setPolls] = useState<Poll[]>([]);
  const [floating, setFloating] = useState<Floating[]>([]);
  const [unread, setUnread] = useState(0);
  const [newPoll, setNewPoll] = useState(false);
  /** Whom a host shows large to everyone, and what the organization keeps from this person as a guest. */
  const [spotlight, setSpotlight] = useState("");
  const [guest, setGuest] = useState<{ noChat?: boolean; noShare?: boolean }>();
  const seq = useRef(0);
  const namesRef = useRef(names);
  namesRef.current = names;

  const handle = useCallback((m: ServerMessage): boolean => {
    switch (m.t) {
      case "welcome": {
        const st = m.x as { rules: Rules; chat: ChatLine[]; polls: Poll[]; spotlight?: string; guest?: { noChat?: boolean; noShare?: boolean } } | undefined;
        if (st) { setSpotlight(st.spotlight ?? ""); setGuest(st.guest); setRules(st.rules); setChat(st.chat); setPolls(st.polls); }
        return false;
      }
      case "spotlight": setSpotlight(m.id ?? ""); return true;
      case "rules": setRules(m.x as Rules); return true;
      case "chat":
        setChat((c) => [...c.slice(-199), m.x as ChatLine]);
        setUnread((n) => n + 1);
        return true;
      case "poll": {
        const p = m.x as Poll;
        setPolls((ps) => {
          if (!ps.some((x) => x.id === p.id)) setNewPoll(true);
          return ps.some((x) => x.id === p.id) ? ps.map((x) => (x.id === p.id ? p : x)) : [...ps, p];
        });
        return true;
      }
      case "react": {
        const key = ++seq.current;
        setFloating((f) => [...f.slice(-5), { key, name: namesRef.current(m.from ?? ""), what: String(m.x) }]);
        setTimeout(() => setFloating((f) => f.filter((x) => x.key !== key)), 4000);
        return true;
      }
    }
    return false;
  }, []);

  return { spotlight, guest, rules, chat, polls, floating, unread, clearUnread: () => setUnread(0), newPoll, seenPoll: () => setNewPoll(false), handle };
}

/** Reactions rising at the bottom of the stage, each with who sent it. */
export function FloatingReactions({ list }: { list: Floating[] }) {
  return (
    <div aria-live="polite" className="pointer-events-none absolute start-24 bottom-8 flex flex-col-reverse gap-6">
      {list.map((f) => (
        <span key={f.key} className="flex animate-[rise_4s_ease-out_forwards] items-center gap-6 text-small">
          <span className="text-h3" aria-hidden>{REACTIONS[f.what]}</span><bdi>{f.name}</bdi>
        </span>
      ))}
    </div>
  );
}

export function ReactionBar({ onPick }: { onPick: (what: string) => void }) {
  const { t } = useI18n();
  return (
    <div role="group" aria-label={t("collab.reactions")} className="flex gap-4 rounded-pill bg-surface px-12 py-6 text-text shadow-pop">
      {Object.entries(REACTIONS).map(([k, e]) => (
        <button key={k} type="button" onClick={() => onPick(k)} aria-label={t(`collab.react_${k}`)} title={t(`collab.react_${k}`)}
          className="flex size-40 items-center justify-center rounded-pill text-h3 hover:bg-subtle">{e}</button>
      ))}
    </div>
  );
}

export function ChatPanel({ chat, secret, rules, runs, guestsOff, selfId, send }: { guestsOff?: boolean; chat: ChatLine[]; secret: boolean; rules: Rules; runs: boolean; selfId?: string; send: (m: object) => void }) {
  const { t, lang } = useI18n();
  const [text, setText] = useState("");
  const end = useRef<HTMLLIElement>(null);
  useEffect(() => { end.current?.scrollIntoView({ block: "end" }); }, [chat.length]);
  const may = !guestsOff && (runs || rules.chat === "everyone");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const v = text.trim();
    if (!v || !may) return;
    send({ t: "chat", text: v.slice(0, 2000) });
    setText("");
  };
  return (
    <div className="flex h-full flex-col">
      <ol className="flex min-h-0 flex-1 flex-col gap-12 overflow-y-auto">
        {chat.length === 0 && <li className="py-24 text-center text-small text-muted">{t("collab.noMessages")}</li>}
        {chat.map((c, i) => {
          const mine = c.from === selfId;
          const first = i === 0 || chat[i - 1]!.from !== c.from;
          return (
            <li key={c.id} className={cx("flex flex-col", mine ? "items-end" : "items-start")}>
              {first && <p className="mb-4 text-caption"><span className="font-medium"><bdi>{mine ? t("room.you") : c.name}</bdi></span> <span className="text-muted" dir="ltr">{clock(lang, new Date(c.at))}</span></p>}
              <p dir="auto" className={cx("max-w-[85%] rounded-md px-12 py-8 text-small whitespace-pre-wrap break-words", mine ? "bg-lav-soft" : "bg-canvas", c.unreadable && "text-muted")}>{c.unreadable ? t("collab.unreadable") : c.text}</p>
            </li>
          );
        })}
        <li ref={end} aria-hidden className="h-0" />
      </ol>
      <form onSubmit={submit} className="mt-12 flex items-center gap-8 rounded-pill ps-16 pe-4 ring-1 ring-line-2">
        <TextInput aria-label={t("collab.messageEveryone")} placeholder={may ? t("collab.messageEveryone") : t(guestsOff ? "collab.chatGuests" : rules.chat === "off" ? "collab.chatOff" : "collab.chatHosts")}
          value={text} disabled={!may} maxLength={2000} onChange={(e) => setText(e.target.value)} dir="auto" className="px-0! ring-0! focus:ring-0!" />
        <IconButton type="submit" icon="send" label={t("collab.send")} disabled={!may || !text.trim()} />
      </form>
      <p className="mt-8 text-caption text-muted">{t(secret ? "collab.chatSecret" : "collab.chatKept")}</p>
    </div>
  );
}

export function PollsPanel({ polls, runs, send }: { polls: Poll[]; runs: boolean; send: (m: object) => void }) {
  const { t } = useI18n();
  const [creating, setCreating] = useState(false);
  return (
    <div className="flex flex-col gap-16">
      {runs && (creating ? <NewPoll send={send} onDone={() => setCreating(false)} /> : (
        <Button kind="secondary" icon="plus" onClick={() => setCreating(true)} className="self-start">{t("collab.newPoll")}</Button>
      ))}
      {polls.length === 0 && !creating && <p className="py-24 text-center text-small text-muted">{t("collab.noPolls")}</p>}
      {[...polls].reverse().map((p) => <PollCard key={p.id} p={p} runs={runs} send={send} />)}
    </div>
  );
}

function NewPoll({ send, onDone }: { send: (m: object) => void; onDone: () => void }) {
  const { t } = useI18n();
  const [question, setQuestion] = useState("");
  const [options, setOptions] = useState(["", ""]);
  const [multiple, setMultiple] = useState(false);
  const [anonymous, setAnonymous] = useState(false);
  const filled = options.map((o) => o.trim()).filter(Boolean);
  const ok = question.trim() !== "" && filled.length >= 2;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!ok) return;
    send({ t: "poll_new", poll: { question: question.trim(), options: filled, multiple, anonymous } });
    onDone();
  };
  return (
    <form onSubmit={submit} className="flex flex-col gap-12 rounded-md bg-canvas p-14">
      <label className="flex flex-col gap-6 text-small">
        <span className="text-muted">{t("collab.question")}</span>
        <TextInput value={question} maxLength={300} onChange={(e) => setQuestion(e.target.value)} dir="auto" autoFocus />
      </label>
      {options.map((o, i) => (
        <div key={i} className="flex items-center gap-6">
          <TextInput aria-label={t("collab.option", { count: i + 1 })} placeholder={t("collab.option", { count: i + 1 })} value={o} maxLength={200} dir="auto"
            onChange={(e) => setOptions(options.map((x, j) => (j === i ? e.target.value : x)))} />
          {options.length > 2 && <IconButton icon="x" label={t("collab.removeOption")} kind="ghost" size={32} onClick={() => setOptions(options.filter((_, j) => j !== i))} />}
        </div>
      ))}
      {options.length < 10 && <Button kind="ghost" icon="plus" onClick={() => setOptions([...options, ""])} className="self-start">{t("collab.addOption")}</Button>}
      <Checkbox checked={multiple} onChange={setMultiple} label={t("collab.multiple")} />
      <Checkbox checked={anonymous} onChange={setAnonymous} label={t("collab.anonymous")} />
      <div className="flex justify-end gap-8">
        <Button kind="ghost" onClick={onDone}>{t("room.cancel")}</Button>
        <Button type="submit" disabled={!ok}>{t("collab.ask")}</Button>
      </div>
    </form>
  );
}

function PollCard({ p, runs, send }: { p: Poll; runs: boolean; send: (m: object) => void }) {
  const { t } = useI18n();
  const [chosen, setChosen] = useState<number[]>(p.mine ?? []);
  useEffect(() => setChosen(p.mine ?? []), [p.mine]);
  const total = p.counts ? p.counts.reduce((a, b) => a + b, 0) : 0;
  // Hosts follow the results; everyone else answers while it is open and hasn't seen results, then sees them once shared.
  const answering = p.open && !runs && (!p.counts || !p.mine?.length);
  const pick = (i: number) => setChosen(p.multiple ? (chosen.includes(i) ? chosen.filter((x) => x !== i) : [...chosen, i]) : [i]);
  const top = p.counts ? Math.max(...p.counts) : 0;
  return (
    <section className="flex flex-col gap-8">
      <p className="text-caption text-muted">
        {p.open ? t("collab.live") : t("collab.ended")} · {t("collab.answered", { count: p.answered })}{p.anonymous && <> · {t("collab.anonymousTag")}</>}
      </p>
      <h3 className="text-small font-medium"><bdi>{p.question}</bdi></h3>
      {p.options.map((o, i) => {
        const n = p.counts?.[i] ?? 0;
        const pct = total ? Math.round((n / total) * 100) : 0;
        const mine = p.mine?.includes(i);
        return p.counts && !answering ? (
          <div key={i} className="rounded-md px-14 py-10 ring-1 ring-line">
            <div className="flex items-center justify-between gap-8 text-small">
              <span className="flex items-center gap-6"><bdi>{o}</bdi>{mine && <Icon name="check" size={14} label={t("collab.yourChoice")} />}</span>
              <span className={cx(n === top && n > 0 ? "font-medium text-violet" : "text-muted")} dir="ltr">{pct}%</span>
            </div>
            <div className="mt-6 h-6 rounded-pill bg-canvas"><div className={cx("h-6 rounded-pill", n === top && n > 0 ? "bg-violet" : "bg-lav")} style={{ width: `${pct}%` }} /></div>
            {p.voters?.[i]?.length ? <p className="mt-6 text-caption text-muted"><bdi>{p.voters[i]!.join("، ")}</bdi></p> : null}
          </div>
        ) : (
          <label key={i} className={cx("flex items-center gap-10 rounded-md px-14 py-10 text-small ring-inset", chosen.includes(i) ? "bg-lav-soft ring-2 ring-lav-deep" : "ring-1 ring-line")}>
            <input type={p.multiple ? "checkbox" : "radio"} name={`poll-${p.id}`} checked={chosen.includes(i)} disabled={!p.open} onChange={() => pick(i)} className="size-16 accent-ink" />
            <bdi>{o}</bdi>
          </label>
        );
      })}
      {answering && (
        <Button disabled={chosen.length === 0} onClick={() => send({ t: "vote", pollId: p.id, choices: chosen })} className="self-end">
          {p.mine?.length ? t("collab.changeVote") : t("collab.vote")}
        </Button>
      )}
      {!runs && p.open && !p.counts && p.mine?.length ? <p className="text-caption text-muted">{t("collab.resultsLater")}</p> : null}
      {runs && p.open && (
        <div className="flex flex-wrap gap-8">
          <Button kind="secondary" onClick={() => send({ t: "poll_end", pollId: p.id })}>{t("collab.endPoll")}</Button>
          {!p.shared && <Button onClick={() => send({ t: "poll_share", pollId: p.id })}>{t("collab.shareResults")}</Button>}
        </div>
      )}
      {runs && !p.open && !p.shared && <Button onClick={() => send({ t: "poll_share", pollId: p.id })} className="self-start">{t("collab.shareResults")}</Button>}
    </section>
  );
}

export function HostControls({ rules, locked, send, people }: { rules: Rules; locked: boolean; send: (m: object) => void; people: PeerView[] }) {
  const { t } = useI18n();
  const set = (patch: Partial<Rules>) => send({ t: "rules", rules: { ...rules, ...patch } });
  const row = (title: string, hint: string, checked: boolean, onChange: (v: boolean) => void) => (
    <div className="flex items-center justify-between gap-12 border-b border-line py-12">
      <div className="min-w-0"><p className="text-small font-medium">{title}</p><p className="text-caption text-muted">{hint}</p></div>
      <Switch checked={checked} label={title} onChange={onChange} />
    </div>
  );
  const speaking = people.filter((p) => p.media.mic && p.role !== "host" && p.role !== "cohost").length;
  return (
    <div className="flex h-full flex-col">
      {row(t("collab.lock"), t("collab.lockHint"), locked, (v) => send({ t: "lock", on: v }))}
      <h3 className="pt-16 pb-4 text-small font-medium">{t("collab.letPeople")}</h3>
      {row(t("collab.shareScreen"), t(rules.share === "everyone" ? "collab.everyone" : "collab.hostsOnly"), rules.share === "everyone", (v) => set({ share: v ? "everyone" : "hosts" }))}
      {row(t("collab.sendChat"), t(rules.chat === "everyone" ? "collab.everyone" : "collab.hostsOnly"), rules.chat === "everyone", (v) => set({ chat: v ? "everyone" : "hosts" }))}
      {row(t("collab.sendReactions"), t(rules.reactions ? "collab.everyone" : "collab.hostsOnly"), rules.reactions, (v) => set({ reactions: v }))}
      {row(t("collab.turnOnMic"), t(rules.unmute ? "collab.everyone" : "collab.whenAsked"), rules.unmute, (v) => set({ unmute: v }))}
      <div className="mt-auto flex gap-8 pt-16">
        <Button kind="secondary" icon="mic-off" disabled={speaking === 0} onClick={() => send({ t: "mute_all" })}>{t("collab.muteEveryone")}</Button>
        <Button kind="secondary" icon="hand" disabled={!people.some((p) => p.hand)} onClick={() => send({ t: "lower_all" })}>{t("collab.lowerAll")}</Button>
      </div>
    </div>
  );
}
