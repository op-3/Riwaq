import { createClient } from "@riwaq/api-client";

// Several requests fail together when a session ends: only the first redirect counts.
let leaving = false;
if (typeof window !== "undefined") addEventListener("pageshow", () => { leaving = false; });

/** Signs in and returns to the same page. action asks the sign-in service to change the password or add a second step. */
export function signIn(action?: "password" | "two_step") {
  if (leaving) return;
  leaving = true;
  const next = action ? "/account" : location.pathname + location.search;
  const lang = document.documentElement.lang;
  location.assign(`/auth/login?${new URLSearchParams({ next, lang, ...(action ? { action } : {}) })}`);
}

export const api = createClient("/api/v1", () => signIn());

export async function signOut() {
  const res = await fetch("/auth/logout", { method: "POST", credentials: "same-origin", headers: { "X-Riwaq-Request": "1" } });
  const body = (await res.json().catch(() => null)) as { redirect?: string } | null;
  location.assign(body?.redirect ?? "/");
}

export type Me = {
  id: string; firstName: string; name: string; email: string; jobTitle: string; lang: string; directory: boolean;
  organization: { nameEn: string; nameAr: string };
};
/** An app as the launcher shows it. Apps that are off, or that the person may not open, are never listed. */
export type LauncherApp = { id: string; url: string; state: "on" | "maintenance" | "unavailable" };
export type Opening = LauncherApp & {
  allowed: boolean;
  reason?: "unavailable" | "maintenance" | "app_off" | "no_access" | "unknown_app";
  endedAt?: string;
};
