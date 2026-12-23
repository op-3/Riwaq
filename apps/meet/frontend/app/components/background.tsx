import { useI18n } from "@riwaq/i18n";
import { Button, Dialog, Icon, cx, type IconName } from "@riwaq/ui";
import { IMAGES, type Backdrop } from "../lib/background";
import type { LocalMedia } from "../lib/devices";
import { Video } from "./preview";

/** This browser can put something behind a person. */
export const canReplace = () => typeof WebAssembly === "object" && "captureStream" in HTMLCanvasElement.prototype;

/** What is behind the person: nothing changed, blurred, or one of the drawings that come with Meet. */
export function BackgroundDialog({ media, mirror, onPick, onClose }: { media: LocalMedia; mirror: boolean; onPick: (b: Backdrop) => unknown; onClose: () => void }) {
  const { t } = useI18n();
  const option = (b: Backdrop, inside: React.ReactNode) => (
    <button key={b} type="button" aria-pressed={media.backdrop === b} aria-label={t(`background.${b || "none"}`)} title={t(`background.${b || "none"}`)} onClick={() => void onPick(b)}
      className={cx("flex aspect-[3/2] items-center justify-center overflow-hidden rounded-md bg-canvas ring-inset", media.backdrop === b ? "ring-3 ring-violet" : "ring-1 ring-line hover:ring-line-2")}>{inside}</button>
  );
  const icon = (n: IconName) => <Icon name={n} size={22} />;
  return (
    <Dialog width={520} title={t("background.title")} description={t("background.hint")} onClose={onClose} footer={<Button onClick={onClose}>{t("devices.done")}</Button>}>
      <div className="relative aspect-video w-full shrink-0 overflow-hidden rounded-lg bg-lav">
        {media.cam && media.camOn ? <Video track={media.cam} mirror={mirror} /> : <p role="status" className="flex size-full items-center justify-center p-16 text-center text-small text-muted">{media.camProblem ? t(`devices.${media.camProblem}`) : t(media.camOn ? "devices.camOpening" : "background.camOff")}</p>}
      </div>
      <div role="group" aria-label={t("background.effects")} className="grid grid-cols-3 gap-8">{option("", icon("ban"))}{option("light", <span className="opacity-60">{icon("scan-face")}</span>)}{option("blur", icon("scan-face"))}</div>
      <div role="group" aria-label={t("background.images")} className="grid grid-cols-4 gap-8">
        {(Object.keys(IMAGES) as (keyof typeof IMAGES)[]).map((k) => option(k, <img src={IMAGES[k]} alt="" className="size-full object-cover" />))}
      </div>
    </Dialog>
  );
}
