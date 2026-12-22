import art from "@riwaq/assets/illustrations/no-results.svg";
import { useI18n } from "@riwaq/i18n";
import { ButtonLink, StateMessage } from "@riwaq/ui";

export default function NotFound() {
  const { t } = useI18n();
  return (
    <main className="min-h-dvh bg-canvas">
      <StateMessage page art={art} title={t("state.notFound")} actions={<ButtonLink kind="secondary" to="/">{t("denied.back")}</ButtonLink>}>{t("state.notFoundHint")}</StateMessage>
    </main>
  );
}
