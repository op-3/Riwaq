import mark from "@riwaq/assets/brand/logo/riwaq-mark-light.svg";
import { createContext, use, useCallback, useMemo, type ReactNode } from "react";
import { Outlet, useNavigate, useRouteError, useRouteLoaderData } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { useToast } from "@riwaq/ui";
import { failure, Problem } from "../components/problem";
import { MobileBar, Rail, Sidebar, type NewActions } from "../components/shell";
import { api, type Me, type Meeting } from "../lib/api";
import { localZone } from "../lib/time";

export async function clientLoader() {
  return { me: await api.get<Me>("/me") };
}

function Frame({ children, rail }: { children: ReactNode; rail?: ReactNode }) {
  return (
    <div className="min-h-dvh bg-ink md:flex md:pe-12">
      {rail ?? <div className="hidden w-84 shrink-0 justify-center pt-24 md:flex"><img src={mark} alt="" width={40} height={40} /></div>}
      <div className="relative flex min-h-dvh min-w-0 flex-1 bg-canvas md:my-12 md:min-h-[calc(100dvh-24px)] md:rounded-shell">{children}</div>
    </div>
  );
}

const MeCtx = createContext<{ me: Me; actions: NewActions } | null>(null);
/** The signed-in person and the New meeting actions, for the pages inside the layout. */
export const useMe = () => use(MeCtx)!;

export default function Layout() {
  const { me } = useRouteLoaderData("routes/layout") as { me: Me };
  const { t } = useI18n();
  const toast = useToast();
  const navigate = useNavigate();

  const instant = useCallback(() => api.post<Meeting>("/meetings", {
    kind: "instant", title: t("new.instantTitle", { name: me.firstName || me.name }), timeZone: localZone(),
  }), [me, t]);

  const actions = useMemo<NewActions>(() => ({
    now: () => void instant().then((m) => navigate(`/${m.code}`), (err) => toast({ tone: "bad", text: failure(t, err) })),
    schedule: () => void navigate("/schedule"),
    later: () => void instant().then(async (m) => {
      try {
        await navigator.clipboard.writeText(m.link);
        toast({ tone: "ok", text: t("new.linkReady") });
      } catch {
        // No permission to write the clipboard: the link is shown instead.
        toast({ tone: "ok", text: t("new.linkReadyNoCopy", { link: m.link }) });
      }
    }, (err) => toast({ tone: "bad", text: failure(t, err) })),
  }), [instant, navigate, t, toast]);

  return (
    <MeCtx value={{ me, actions }}>
      <Frame rail={<Rail me={me} />}>
        <Sidebar me={me} actions={actions} />
        <main id="main" className="relative min-w-0 flex-1 px-16 pt-16 pb-120 md:px-24 md:pt-24 md:pb-36">
          <Outlet />
        </main>
      </Frame>
      <MobileBar me={me} actions={actions} />
    </MeCtx>
  );
}

export function ErrorBoundary() {
  const error = useRouteError();
  return <Frame><main className="flex-1"><Problem error={error} /></main></Frame>;
}
