// Supervised viewing as the meeting's people see it: who watches, who approved it, for as long as it lasts. The server
// tells every page before the supervisor receives anything (see live/watch.go); this can't be turned off.
import { Icon } from "@riwaq/ui";
import { useI18n } from "@riwaq/i18n";

export type Watched = { name: string; approver: string; until: number };

export function WatchedPill({ by }: { by: Watched }) {
  const { t } = useI18n();
  return (
    <span role="status" className="flex items-center gap-6 rounded-pill bg-warn-bg px-12 py-4 text-warn">
      <Icon name="eye" size={16} /><bdi>{t("watch.pill", { name: by.name })}</bdi>
    </span>
  );
}

export function WatchedCard({ by, onClose }: { by: Watched; onClose: () => void }) {
  const { t } = useI18n();
  return (
    <div role="alert" className="flex max-w-600 items-center gap-16 rounded-lg bg-warn-bg px-16 py-12 text-ink">
      <Icon name="eye" size={20} className="text-warn" />
      <div className="min-w-0 flex-1">
        <p className="text-small font-medium"><bdi>{t("watch.title", { name: by.name })}</bdi></p>
        <p className="text-caption"><bdi>{t("watch.hint", { approver: by.approver })}</bdi></p>
      </div>
      {/* Closes the explanation only: the pill in the top bar stays while they watch. */}
      <button type="button" onClick={onClose} aria-label={t("ui.close")} className="flex size-32 items-center justify-center rounded-pill hover:bg-surface/60"><Icon name="x" size={16} /></button>
    </div>
  );
}
