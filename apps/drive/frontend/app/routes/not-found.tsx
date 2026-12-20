import noResults from "@riwaq/assets/illustrations/no-results.svg";
import { useI18n } from "@riwaq/i18n";
import { ButtonLink, StateMessage } from "@riwaq/ui";

export default function NotFound() {
  const { t } = useI18n();
  return <StateMessage art={noResults} title={t("state.notFound")} actions={<ButtonLink to="/my-drive">{t("state.toMyDrive")}</ButtonLink>}>{t("state.pageNotFoundHint")}</StateMessage>;
}
