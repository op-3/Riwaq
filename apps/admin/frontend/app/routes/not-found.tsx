import art from "@riwaq/assets/illustrations/no-results.svg";
import { useI18n } from "@riwaq/i18n";
import { ButtonLink, StateMessage } from "@riwaq/ui";

export default function NotFound() {
  const { t } = useI18n();
  return <StateMessage art={art} title={t("state.notFound")} actions={<ButtonLink to="/">{t("state.home")}</ButtonLink>}>{t("state.notFoundHint")}</StateMessage>;
}
