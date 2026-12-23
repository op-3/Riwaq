// A supervisor watching a meeting: view only. Admin opens this page with a one-time ticket in the address's fragment,
// after a second supervisor approved. The page has no camera, microphone, chat or recording, and the server accepts
// none of them from it.
import { useEffect, useRef, useState } from "react";
import { Button, Icon } from "@riwaq/ui";
import { useI18n } from "@riwaq/i18n";
import { TopBar } from "../components/room";
import { Stage } from "../components/stage";
import { WatchedPill, type Watched } from "../components/watching";
import { liveURL, watchAgain } from "../lib/api";
import { Engine, type EngineState } from "../media/engine";
import type { LocalMedia } from "../lib/devices";

const nothing = { micOn: false, camOn: false, mic: null, cam: null, speakerId: "" } as unknown as LocalMedia;

export default function Watch() {
  const { t } = useI18n();
  const [s, setS] = useState<EngineState | null>(null);
  const [by, setBy] = useState<Watched | null>(null);
  const [now, setNow] = useState(Date.now());
  const engine = useRef<Engine | null>(null);
  const first = useRef<string | null>(null);
  useEffect(() => {
    // Read once and taken out of the address, so that it stays in no history. It works once in any case.
    if (first.current === null) {
      first.current = location.hash.slice(1);
      history.replaceState(null, "", location.pathname);
    }
    let resume = "";
    const e = new Engine({
      ticket: async () => {
        const ticket = first.current;
        first.current = "";
        return liveURL(ticket || (await watchAgain.post<{ ticket: string }>("/again", { resume })).ticket);
      },
      onChange: (st) => { if (engine.current === e) setS(st); },
      onMessage: (m) => {
        if (m.t === "welcome") {
          resume = m.resume ?? resume;
          setBy((m.x as { watched?: Watched } | undefined)?.watched ?? null);
        }
      },
    });
    engine.current = e;
    e.start();
    const tick = setInterval(() => setNow(Date.now()), 10_000);
    const bye = () => e.leave();
    window.addEventListener("pagehide", bye);
    return () => { engine.current = null; e.leave(); clearInterval(tick); window.removeEventListener("pagehide", bye); };
  }, []);

  if (!s || s.status === "connecting") return <Center><Icon name="loader-circle" size={28} className="animate-spin" /><p role="status">{t("watch.connecting")}</p></Center>;
  if (s.status === "ended" || s.status === "failed") {
    const known = ["time", "ended", "stopped", "left", "no_access", "replaced", "server_lost"].includes(s.reason ?? "");
    return <Center><Icon name="eye-off" size={28} /><h1 className="text-page">{t("watch.over")}</h1><p className="text-body text-muted">{t(`watch.over_${known ? s.reason : "other"}`)}</p></Center>;
  }
  const minutes = by ? Math.max(1, Math.ceil((by.until - now) / 60000)) : 0;
  return (
    <div className="flex h-dvh flex-col bg-ink text-on-dark">
      <TopBar e2ee={false} s={s} locked={false} pill={by && <WatchedPill by={by} />} />
      <main className="flex min-h-0 flex-1 px-12"><Stage s={s} media={nothing} mirror={false} screen={null} speakerId="" watching /></main>
      <footer className="flex h-88 shrink-0 items-center justify-center gap-12">
        <span className="flex items-center gap-6 rounded-pill bg-warn-bg px-12 py-6 text-small text-warn"><Icon name="eye" size={16} />{t("watch.viewOnly", { count: minutes })}</span>
        <Button kind="danger" onClick={() => engine.current?.leave()}>{t("watch.stop")}</Button>
      </footer>
    </div>
  );
}

function Center({ children }: { children: React.ReactNode }) {
  return <main className="flex min-h-dvh flex-col items-center justify-center gap-12 bg-canvas text-ink">{children}</main>;
}
