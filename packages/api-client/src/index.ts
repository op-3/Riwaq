/** Error body every Riwaq API returns (RFC 9457 problem details). */
export type Problem = { type?: string; title: string; status: number; code: string; detail?: string; requestId?: string; fields?: Record<string, string> };

export class ApiError extends Error {
  constructor(readonly problem: Problem) {
    super(problem.detail ?? problem.title);
    this.name = "ApiError";
  }
  get status() { return this.problem.status; }
  get code() { return this.problem.code; }
}

type Options = { method?: string; body?: unknown; query?: Record<string, string | number | boolean | undefined | null>; signal?: AbortSignal; headers?: Record<string, string> };

/**
 * JSON client for one product API. The session lives in an HttpOnly cookie. The custom
 * header cannot be sent cross-site without a CORS preflight, which is the CSRF defence the
 * server checks together with Origin.
 */
export function createClient(base: string, onSignedOut: () => void) {
  async function request<T>(path: string, { method = "GET", body, query, signal, headers }: Options = {}): Promise<T> {
    const params = new URLSearchParams();
    for (const [k, v] of Object.entries(query ?? {})) if (v !== undefined && v !== null && v !== "") params.set(k, String(v));
    const qs = params.size ? `?${params}` : "";
    const raw = body instanceof Blob || body instanceof FormData;
    const res = await fetch(`${base}${path}${qs}`, {
      method, signal, credentials: "same-origin",
      headers: { "X-Riwaq-Request": "1", Accept: "application/json", ...(body !== undefined && !raw ? { "Content-Type": "application/json" } : {}), ...headers },
      body: body === undefined ? undefined : raw ? (body as BodyInit) : JSON.stringify(body),
    });
    if (res.ok) {
      // 204, and a 202 that only says the work has started, have no body.
      const text = await res.text();
      return (text ? JSON.parse(text) : undefined) as T;
    }
    const problem = (await res.json().catch(() => null)) as Problem | null;
    if (res.status === 401) onSignedOut();
    throw new ApiError(problem ?? { title: res.statusText, status: res.status, code: "unexpected" });
  }
  return {
    get: <T>(path: string, query?: Options["query"], signal?: AbortSignal) => request<T>(path, { query, signal }),
    post: <T = void>(path: string, body?: unknown) => request<T>(path, { method: "POST", body }),
    put: <T = void>(path: string, body?: unknown) => request<T>(path, { method: "PUT", body }),
    patch: <T = void>(path: string, body?: unknown, headers?: Record<string, string>) => request<T>(path, { method: "PATCH", body, headers }),
    delete: <T = void>(path: string, body?: unknown) => request<T>(path, { method: "DELETE", body }),
  };
}
export type Client = ReturnType<typeof createClient>;

export type Page<T> = { items: T[]; total: number };
