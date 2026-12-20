import mark from "@riwaq/assets/brand/logo/riwaq-mark-light.svg";
import { useCallback, useEffect, useRef, useState, type DragEvent, type ReactNode } from "react";
import { Outlet, useRevalidator, useRouteError, useRouteLoaderData } from "react-router";
import { ApiError } from "@riwaq/api-client";
import { useI18n } from "@riwaq/i18n";
import { Icon, useToast } from "@riwaq/ui";
import { ActionsProvider, LimitsProvider, useActions } from "../components/actions";
import { DetailsPanel } from "../components/details";
import { Problem } from "../components/problem";
import { MobileBar, Rail, Sidebar, useFilePicker } from "../components/shell";
import { UploadPanel } from "../components/upload-panel";
import { api, type Me, type Storage } from "../lib/api";
import { fromDrop, fromInput, placeFiles, type Picked } from "../lib/tree";
import { PlaceCtx, type Place } from "../lib/place";
import { uploads } from "../lib/uploads";

export async function clientLoader() {
  const [me, storage] = await Promise.all([api.get<Me>("/me"), api.get<Storage>("/storage").catch(() => null)]);
  return { me, storage };
}
// Every change revalidates, so the storage card follows uploads and deletions.
export const shouldRevalidate = () => true;

function Frame({ children, rail }: { children: ReactNode; rail?: ReactNode }) {
  return (
    <div className="min-h-dvh bg-ink md:flex md:pe-12">
      {rail ?? <div className="hidden w-84 shrink-0 justify-center pt-24 md:flex"><img src={mark} alt="" width={40} height={40} /></div>}
      <div className="relative flex min-h-dvh min-w-0 flex-1 bg-canvas md:my-12 md:min-h-[calc(100dvh-24px)] md:rounded-shell">{children}</div>
    </div>
  );
}

export default function Layout() {
  const data = useRouteLoaderData("routes/layout") as { me: Me; storage: Storage | null };
  // A new object comes with every load, after any change: the details panel then reads its item again.
  const [stamp, setStamp] = useState(0);
  useEffect(() => setStamp((n) => n + 1), [data]);
  return (
    <LimitsProvider value={{ limits: data.me.limits }}>
      <ActionsProvider>
        <Body me={data.me} storage={data.storage} stamp={String(stamp)} />
      </ActionsProvider>
    </LimitsProvider>
  );
}

function Body({ me, storage, stamp }: { me: Me; storage: Storage | null; stamp: string }) {
  const { t, format } = useI18n();
  const act = useActions();
  const toast = useToast();
  const { revalidate } = useRevalidator();
  const [place, setPlace] = useState<Place>({ id: null, name: null, writable: true });
  const [dropping, setDropping] = useState(false);
  const depth = useRef(0);

  // What the limits refuse is shown at once; the server checks every upload again.
  const refuse = useCallback((f: File) => {
    if (me.limits.maxFileBytes && f.size > me.limits.maxFileBytes) return "file_too_large";
    const ext = f.name.includes(".") ? f.name.slice(f.name.lastIndexOf(".") + 1).toLowerCase() : "";
    if (ext && me.limits.blocked?.includes(ext)) return "blocked_type";
    return undefined;
  }, [me.limits]);

  const start = useCallback(async (picked: Picked[]) => {
    if (!picked.length) return;
    if (!place.writable) return toast({ tone: "bad", text: t("errors.forbidden") });
    try {
      uploads.add(await placeFiles(picked, place.id, place.name, place.space), refuse);
      revalidate(); // folders made for a dropped folder show at once
    } catch (err) {
      toast({ tone: "bad", text: err instanceof ApiError ? t("errors.other") : t("errors.network") });
    }
  }, [place, refuse, revalidate, toast, t]);

  const picker = useFilePicker((files) => void start(fromInput(files)));

  // A finished upload shows in its folder; several finishing together reload once.
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const off = uploads.onFinished(() => { clearTimeout(timer); timer = setTimeout(revalidate, 400); });
    return () => { off(); clearTimeout(timer); };
  }, [revalidate]);

  const files = (e: DragEvent) => e.dataTransfer.types.includes("Files");
  const drop = {
    onDragEnter: (e: DragEvent) => { if (files(e)) { depth.current++; setDropping(true); } },
    onDragLeave: (e: DragEvent) => { if (files(e) && --depth.current <= 0) { depth.current = 0; setDropping(false); } },
    onDragOver: (e: DragEvent) => { if (files(e)) e.preventDefault(); },
    onDrop: (e: DragEvent) => {
      if (!files(e)) return;
      e.preventDefault();
      depth.current = 0;
      setDropping(false);
      void fromDrop(e.dataTransfer).then(start, () => toast({ tone: "bad", text: t("errors.other") }));
    },
  };

  return (
    <PlaceCtx value={setPlace}>
      <Frame rail={<Rail me={me} />}>
        <Sidebar storage={storage} onNewFolder={() => act.newFolder(place.id, place.space)} onUpload={picker.open} />
        <div className="flex min-w-0 flex-1 gap-16 md:pe-12" {...drop}>
          <main id="main" className="relative min-w-0 flex-1 px-16 pt-16 pb-120 md:px-24 md:pt-24 md:pb-36">
            {storage?.organizationFull && <p role="status" className="mb-16 rounded-lg bg-bad-bg px-16 py-12 text-small text-bad">{t("storage.organizationFull")}</p>}
            <Outlet />
            {dropping && (
              <div className="pointer-events-none absolute inset-8 z-20 flex flex-col items-center justify-center gap-10 rounded-2xl border-2 border-dashed border-violet bg-lav-soft/90 text-violet">
                <Icon name="upload" size={32} />
                <p className="text-card">{place.name ? t("upload.dropInto", { folder: place.name }) : t("upload.dropMyDrive")}</p>
                <p className="text-small">{t("upload.limit", { size: format.bytes(me.limits.maxFileBytes) })}</p>
              </div>
            )}
          </main>
          {act.detailsId && <DetailsPanel id={act.detailsId} stamp={stamp} />}
        </div>
      </Frame>
      <MobileBar onNewFolder={() => act.newFolder(place.id, place.space)} onUpload={picker.open} />
      {picker.inputs}
      <UploadPanel />
    </PlaceCtx>
  );
}

export function ErrorBoundary() {
  const error = useRouteError();
  return <Frame><main className="flex-1"><Problem error={error} /></main></Frame>;
}
