import { ApiError, createClient } from "@riwaq/api-client";

/** The setup wizard's API. It is served at the root of the server's own address, never under a product's path. */
export const setupApi = createClient("/setup/api", () => {
  // The setup code is asked for on the first page; a lost session leads back there.
  if (location.pathname !== "/setup") location.assign("/setup");
});

export type Organization = { nameEn: string; nameAr: string; timeZone: string };
export type Administrator = { firstName: string; lastName: string; email: string };
export type Address = { layout: "single-domain" | "subdomains"; site?: string; adminHost?: string; ssoHost?: string; portalHost?: string; tls: "auto" | "own" };
export type Email = { skip: boolean; host?: string; port?: number; security?: "starttls" | "tls" | "none"; username?: string; fromAddress?: string; fromName?: string };
export type Step = { name: string; state: "waiting" | "running" | "done" | "failed"; startedAt?: string; endedAt?: string };
export type Line = { at: string; level: string; text: string };
export type Progress = { steps: Step[]; log: Line[]; failure?: { step: string; code: string; detail: string }; startedAt?: string; endedAt?: string };
export type Requirements = {
  measured: boolean; checkedAt?: string; os?: string; supported: boolean; arch?: string; cpus?: number; memoryBytes?: number; diskFreeBytes?: number;
  ports: { port: number; free: boolean }[]; docker?: string; minimum: { cpus: number; memoryBytes: number; diskBytes: number }; agent: "connected" | "unreachable" | "absent";
};
export type SetupState = {
  phase: "collecting" | "installing" | "failed" | "done"; version: string;
  answers: { lang: "" | "en" | "ar"; organization?: Organization; administrator?: Administrator; address?: Address; email?: Email; security?: { level: "standard" | "government" }; apps?: { drive: boolean; driveHost?: string; meet?: boolean; meetHost?: string }; meetings?: { mediaAddress: string; media: boolean; recording: boolean; captions: boolean } };
  hasPassword: boolean; hasMailPassword: boolean; certificate: { problem: "" | "pair" | "expired" | "names" } | null;
  requirements: Requirements; progress: Progress; adminUrl?: string; missing: string[];
  /** The organization's own certificate authorities given to setup, with their PEM to send the whole set back. */
  authorities: (import("../components/authority").Authority & { pem: string })[];
};

/** The steps of the rail, in order. Database and storage are not choices: Riwaq runs its own, on this server. */
export const STEPS = [
  { key: "welcome", path: "/setup" },
  { key: "requirements", path: "/setup/requirements" },
  { key: "organization", path: "/setup/organization" },
  { key: "administrator", path: "/setup/administrator" },
  { key: "address", path: "/setup/address" },
  { key: "email", path: "/setup/email" },
  { key: "security", path: "/setup/security" },
  { key: "apps", path: "/setup/apps" },
  { key: "meetings", path: "/setup/meetings" },
  { key: "review", path: "/setup/review" },
] as const;

/** The steps to go through: Meetings only with Riwaq Meet. */
export const stepsFor = (s: Pick<SetupState, "answers">) => STEPS.filter((x) => x.key !== "meetings" || s.answers.apps?.meet);

export const next = (key: string) => STEPS[STEPS.findIndex((s) => s.key === key) + 1]?.path ?? "/setup/review";
export const previous = (key: string) => STEPS[Math.max(0, STEPS.findIndex((s) => s.key === key) - 1)]?.path ?? "/setup";

/** What the requirements say, per row: ok, warn (below the minimum) or unknown (not measured). */
export function verdicts(r: Requirements) {
  const at = (v: number | undefined, min: number) => (v === undefined ? "unknown" : v >= min ? "ok" : "bad");
  return {
    os: !r.measured ? "unknown" : r.supported ? "ok" : "bad",
    cpus: at(r.cpus, r.minimum.cpus),
    memory: at(r.memoryBytes, r.minimum.memoryBytes),
    disk: at(r.diskFreeBytes, r.minimum.diskBytes),
    ports: !r.measured || r.ports.length === 0 ? "unknown" : r.ports.every((p) => p.free) ? "ok" : "bad",
    agent: r.agent === "connected" ? "ok" : "bad",
  } as const;
}

/** A subdomain layout is derived from the one domain the organization owns. */
export function hostsFor(domain: string, layout: Address["layout"]): Address {
  const d = domain.trim().toLowerCase();
  return layout === "single-domain" ? { layout, site: d, tls: "auto" } : { layout, portalHost: `portal.${d}`, adminHost: `admin.${d}`, ssoHost: `id.${d}`, tls: "auto" };
}
export const domainOf = (a?: Address) => (a ? (a.layout === "single-domain" ? a.site ?? "" : (a.adminHost ?? "").replace(/^admin\./, "")) : "");

/**
 * Runs a request again while the server is briefly out of reach: during installation the web server restarts with
 * its final addresses, and the progress page must stay. Any answer from Riwaq itself, and a stop of the page, end
 * it at once; after `limit` milliseconds the last failure is shown.
 */
export async function throughRestarts<T>(load: () => Promise<T>, signal: AbortSignal, limit = 90_000, pause = 1500): Promise<T> {
  const until = Date.now() + limit;
  for (;;) {
    try {
      return await load();
    } catch (e) {
      const passing = e instanceof ApiError ? [502, 503, 504].includes(e.status) : e instanceof TypeError;
      if (!passing || signal.aborted || Date.now() + pause > until) throw e;
      await new Promise<void>((resolve, reject) => {
        const timer = setTimeout(resolve, pause);
        signal.addEventListener("abort", () => { clearTimeout(timer); reject(signal.reason); }, { once: true });
      });
    }
  }
}

/**
 * Whether setup has really closed, seen from this page: the wizard is the last thing removed, and from then on its
 * address answers with a redirect to Admin instead of the wizard. Asked every `pause` milliseconds for `limit`.
 */
export async function setupGone(signal: AbortSignal, limit = 60_000, pause = 1000): Promise<boolean> {
  const until = Date.now() + limit;
  while (!signal.aborted && Date.now() < until) {
    try {
      const res = await fetch("/setup/api/state", { redirect: "manual", credentials: "same-origin", headers: { "X-Riwaq-Request": "1", Accept: "application/json" }, signal });
      if (res.type === "opaqueredirect") return true;
    } catch {
      // The connection may drop while the wizard stops; ask again.
    }
    await new Promise((resolve) => setTimeout(resolve, pause));
  }
  return false;
}
