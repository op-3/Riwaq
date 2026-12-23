import mark from "@riwaq/assets/brand/logo/riwaq-mark-dark.svg";
import { Link, Outlet, useNavigate, useRouteError, useRouteLoaderData } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Avatar, Icon, Menu } from "@riwaq/ui";
import { Problem } from "../components/problem";
import { api, signOut, type Me } from "../lib/api";

export async function clientLoader() {
  return api.get<Me>("/me");
}

export function useMe() {
  return useRouteLoaderData("routes/layout") as Me;
}

/** The dark frame with the light page inside, as in every Portal screen. */
function Frame({ children }: { children: React.ReactNode }) {
  return (
    <div className="min-h-dvh bg-ink md:p-12">
      <div className="relative flex min-h-dvh flex-col overflow-hidden bg-canvas md:min-h-[calc(100dvh-24px)] md:rounded-shell">{children}</div>
    </div>
  );
}

function Brand() {
  const { t } = useI18n();
  return (
    <Link to="/" aria-label={t("brand")} className="flex items-center gap-10 rounded-pill">
      <img src={mark} alt="" width={34} height={34} className="max-md:size-40" />
      <span className="text-section max-md:hidden">{t("brand")}</span>
    </Link>
  );
}

export default function Layout() {
  const { t, lang, setLang } = useI18n();
  const me = useMe();
  const navigate = useNavigate();
  const other = lang === "ar" ? "en" : "ar";
  return (
    <Frame>
      <header className="flex items-center justify-between gap-12 px-16 pt-16 md:px-36 md:pt-28">
        <Brand />
        <div className="flex min-w-0 items-center gap-8">
          {/* On a phone only the icon shows; the button keeps the language's name as its name. */}
          <button type="button" onClick={() => setLang(other)} lang={other} aria-label={t(`langName.${other}`)}
            className="touch-target flex h-44 shrink-0 items-center justify-center gap-8 rounded-pill bg-surface px-16 text-small hover:bg-lav-soft max-md:w-44 max-md:px-0">
            <Icon name="languages" size={18} /><span className="max-md:hidden">{t(`langName.${other}`)}</span>
          </button>
          <Menu label={`${t("menu.account")}: ${me.name}`} className="min-w-240"
            triggerClassName="flex h-44 min-w-0 max-w-260 items-center gap-10 rounded-pill bg-ink ps-4 pe-14 text-small text-on-dark max-md:bg-transparent max-md:p-0"
            trigger={<><Avatar name={me.name} size={36} className="max-md:size-44!" /><span className="truncate max-md:hidden"><bdi>{me.name}</bdi></span><Icon name="chevron-down" size={14} className="text-on-dark-muted max-md:hidden" /></>}
            items={[
              { label: t("menu.settings"), icon: "user", onSelect: () => navigate("/account") },
              { label: t("menu.security"), icon: "shield", onSelect: () => navigate("/account#security") },
              { label: `${t("menu.language")}: ${t(`langName.${other}`)}`, icon: "languages", onSelect: () => setLang(other) },
              "separator",
              { label: t("menu.signOut"), icon: "log-out", onSelect: () => void signOut() },
            ]} />
        </div>
      </header>
      <main id="main" className="flex flex-1 flex-col px-16 pb-24 md:px-36">
        <Outlet />
      </main>
    </Frame>
  );
}

export function ErrorBoundary() {
  const error = useRouteError();
  return <Frame><header className="px-16 pt-16 md:px-36 md:pt-28"><Brand /></header><Problem error={error} /></Frame>;
}
