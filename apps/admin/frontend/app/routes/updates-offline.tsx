import art from "@riwaq/assets/illustrations/add-files.svg";
import { useRef, useState } from "react";
import { Link, useNavigate } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Card, Progress } from "@riwaq/ui";
import { requestKey, Stale, steady } from "../components/monitoring-parts";
import { UpdateResult, UpdatesNotices, UpdatesTop, useUpdatesMay } from "../components/updates-parts";
import { api, type Operation, type PackageUpload, type UpdatesView } from "../lib/api";
import type { Route } from "./+types/updates-offline";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return steady("updates-offline", async () => {
    const view = await api.get<UpdatesView>("/updates", undefined, request.signal);
    const imports = view.agent.state === "connected" ? (await api.get<{ items: Operation[] }>("/agent/operations", { kind: "release", limit: 20 }, request.signal)).items : [];
    return { view, imports };
  }, request.signal);
}

const PART = 16 << 20; // below the server's 64 MB part limit; small enough to lose little when a connection drops
const SUFFIX = ".riwaq-offline.tar";
const MAX = 64 * 1024 ** 3;

/** Where an unfinished upload of this file can continue. Kept in this browser only, keyed by the file's identity. */
const resumeKey = (f: File) => `riwaq.upload:${f.name}:${f.size}:${f.lastModified}`;

export default function UpdatesOffline({ loaderData: { data: { view: v, imports }, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const may = useUpdatesMay()("change");
  const navigate = useNavigate();
  const input = useRef<HTMLInputElement>(null);
  const [sent, setSent] = useState<{ name: string; done: number; size: number } | null>(null);
  const [problem, setProblem] = useState("");
  const [over, setOver] = useState(false);
  const ready = may && v.agent.state === "connected" && !v.running && !sent;

  const upload = async (f: File | undefined) => {
    setProblem("");
    if (!f) return;
    if (!f.name.endsWith(SUFFIX)) return setProblem(t("updates.offlineWrongFile"));
    if (f.size < 1024 || f.size > MAX) return setProblem(t("updates.offlineSize"));
    setSent({ name: f.name, done: 0, size: f.size });
    try {
      let u: PackageUpload | null = null;
      const saved = localStorage.getItem(resumeKey(f));
      if (saved) u = await api.get<PackageUpload>(`/updates/packages/${saved}`).catch(() => null);
      if (!u || u.size !== f.size) {
        u = await api.post<PackageUpload>("/updates/packages", { size: f.size });
        localStorage.setItem(resumeKey(f), u.id);
      }
      while (u.offset < u.size) {
        const part = f.slice(u.offset, Math.min(u.offset + PART, u.size), "application/octet-stream");
        try {
          u = await api.patch<PackageUpload>(`/updates/packages/${u.id}`, part, { "Upload-Offset": String(u.offset) });
        } catch (error) {
          // Another tab or a lost answer moved the upload on: continue from where the server is.
          if (error instanceof ApiError && error.code === "offset") u = await api.get<PackageUpload>(`/updates/packages/${u.id}`);
          else throw error;
        }
        setSent({ name: f.name, done: u.offset, size: u.size });
      }
      const op = await api.post<Operation>(`/updates/packages/${u.id}/import`, { key: requestKey() });
      localStorage.removeItem(resumeKey(f));
      void navigate(`/updates/operations/${op.id}`);
    } catch (error) {
      const key = error instanceof ApiError ? `error.${error.code}` : "";
      const text = key ? t(key, { detail: (error as ApiError).problem.detail ?? "" }) : "";
      setProblem(!key || text === key ? t("updates.offlineInterrupted") : text);
      setSent(null);
    }
  };

  return (
    <>
      <title>{`${t("updates.tabs.offline")} · Riwaq Admin`}</title>
      <UpdatesTop />
      <Stale stale={stale} />
      <div className="flex flex-col gap-16">
        <UpdatesNotices v={v} />
        <Alert tone="info" title={t("updates.offlineTitle")}>{t("updates.offlineAbout")}</Alert>
        {problem && <Alert tone="bad" title={problem} />}
        <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1.8fr)_minmax(0,1fr)]">
          <section aria-label={t("updates.offlineDrop")}
            onDragOver={(e) => { if (ready) { e.preventDefault(); setOver(true); } }} onDragLeave={() => setOver(false)}
            onDrop={(e) => { e.preventDefault(); setOver(false); if (ready) void upload(e.dataTransfer.files[0]); }}
            className={`flex flex-col items-center rounded-lg border-2 border-dashed px-24 py-48 text-center ${over ? "border-lav-deep bg-lav-soft" : "border-lav"}`}>
            <img src={art} alt="" width={180} height={180} />
            {sent ? (
              <div className="mt-20 w-full max-w-420">
                <p className="text-body font-medium"><bdi>{sent.name}</bdi></p>
                <Progress className="mt-12" tone="lav" value={(sent.done / sent.size) * 100} label={t("updates.offlineSending")} />
                <p className="mt-8 text-small text-muted">{t("updates.offlineProgress", { done: format.bytes(sent.done), size: format.bytes(sent.size) })}</p>
              </div>
            ) : (
              <>
                <h2 className="mt-20 text-section">{t("updates.offlineDrop")}</h2>
                <p className="mt-6 text-small text-muted">{t("updates.offlineLimit")}</p>
                {ready && <Button className="mt-20" icon="upload" onClick={() => input.current?.click()}>{t("updates.chooseFile")}</Button>}
                <input ref={input} type="file" accept={SUFFIX} hidden onChange={(e) => { void upload(e.target.files?.[0]); e.target.value = ""; }} />
              </>
            )}
          </section>
          <Card title={t("updates.offlineHistory")}>
            {imports.length === 0 ? <p className="text-small text-muted">{t("updates.offlineNone")}</p> : (
              <ul>
                {imports.map((o) => {
                  const version = o.steps.find((s) => s.name === "finish")?.detail;
                  return (
                    <li key={o.id} className="flex items-center justify-between gap-12 border-t border-line py-14 first:border-t-0 first:pt-0 last:pb-0">
                      <div className="min-w-0">
                        <Link to={`/updates/operations/${o.id}`} className="font-medium underline"><bdi dir="ltr">{version || t("updates.offlinePackage")}</bdi></Link>
                        <p className="text-small text-muted">{format.date(o.createdAt)}</p>
                      </div>
                      <UpdateResult op={o} />
                    </li>
                  );
                })}
              </ul>
            )}
          </Card>
        </div>
      </div>
    </>
  );
}
