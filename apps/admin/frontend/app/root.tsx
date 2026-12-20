import { useCallback, useState, type ReactNode } from "react";
import { Links, Meta, Outlet, Scripts, ScrollRestoration, useRouteError } from "react-router";
import { detectLang, I18nProvider, saveLang, type Lang } from "@riwaq/i18n";
import { Spinner, ToastProvider } from "@riwaq/ui";
import "./app.css";
import { Problem } from "./components/problem";
import { messages } from "./messages";

export function Layout({ children }: { children: ReactNode }) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head>
        <meta charSet="utf-8" />
        <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover" />
        <meta name="theme-color" content="#1e1e20" />
        <meta name="robots" content="noindex" />
        <title>Riwaq Admin</title>
        <link rel="icon" type="image/svg+xml" href={`${import.meta.env.BASE_URL}icon.svg`} />
        <Meta />
        <Links />
      </head>
      <body>
        {children}
        <ScrollRestoration />
        <Scripts />
      </body>
    </html>
  );
}

function Providers({ children }: { children: ReactNode }) {
  const [lang, setLang] = useState<Lang>(() => detectLang());
  const change = useCallback((next: Lang) => { saveLang(next); setLang(next); }, []);
  return <I18nProvider lang={lang} messages={messages[lang]} onLangChange={change}><ToastProvider>{children}</ToastProvider></I18nProvider>;
}

export default function App() {
  return <Providers><Outlet /></Providers>;
}

export function HydrateFallback() {
  return <div className="flex min-h-dvh items-center justify-center bg-ink text-on-dark"><Spinner size={28} /></div>;
}

export function ErrorBoundary() {
  const error = useRouteError();
  return <Providers><main className="min-h-dvh bg-canvas"><Problem error={error} /></main></Providers>;
}
