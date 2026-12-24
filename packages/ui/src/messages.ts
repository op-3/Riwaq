import type { Lang, Messages } from "@riwaq/i18n";

/** Strings the shared components need. Apps merge these under the "ui" key. */
const messages: Record<Lang, Messages> = {
  en: { close: "Close", showPassword: "Show password", selectAll: "Select all", pages: "Pages", page: "Page {page}", previousPage: "Previous page", nextPage: "Next page",
    allApps: "All apps", apps: { drive: "Drive", meet: "Meet" } },
  ar: { close: "إغلاق", showPassword: "إظهار كلمة المرور", selectAll: "تحديد الكل", pages: "الصفحات", page: "الصفحة {page}", previousPage: "الصفحة السابقة", nextPage: "الصفحة التالية",
    allApps: "كل التطبيقات", apps: { drive: "درايف", meet: "الاجتماعات" } },
};
export default messages;
