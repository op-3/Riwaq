import type { Lang, Messages } from "@riwaq/i18n";
import { uiMessages } from "@riwaq/ui";

const en: Messages = {
  ui: uiMessages.en,
  brand: "Riwaq",
  title: "Riwaq Portal",
  greeting: { morning: "Good morning, {name}", afternoon: "Good afternoon, {name}", evening: "Good evening, {name}" },
  apps: { drive: "Drive", meet: "Meet", portal: "Portal", admin: "Admin" },
  about: { drive: "Files and sharing", meet: "Video meetings" },
  launcher: {
    label: "Your apps", notResponding: "Not responding", maintenance: "Being maintained",
    unavailableTitle: "{app} isn\u2019t responding", unavailableHint: "Your files are safe. Try again in a moment.", tryAgain: "Try again",
  },
  empty: { title: "No apps yet", hint: "Your account works, but no one has given you an app yet. Ask your administrator." },
  opening: { title: "Opening {app}", progress: "Opening {app}" },
  denied: {
    title: "You can\u2019t open {app}", ended: "Your access ended on {date}. Ask your administrator to renew it.",
    noAccess: "You haven\u2019t been given {app}. Ask your administrator.", off: "{app} is turned off.", unknown: "There is no app at this address.",
    back: "Back to Portal",
  },
  maintenance: { title: "{app} is being maintained", hint: "It can\u2019t be opened until the work is finished.", check: "Check again" },
  unavailable: { title: "{app} isn\u2019t responding", hint: "Your files are safe. Try again in a moment.", again: "Try again in a moment." },
  account: {
    title: "Account settings", name: "Name", email: "Email", managed: "Your administrator manages your name and email.",
    language: "Language", password: "Password", passwordHint: "Change the password you sign in with.", change: "Change",
    passwordDirectory: "Your organization\u2019s directory manages your password. Change it there.",
    twoStep: "Two-step sign-in", twoStepHint: "Add an authenticator app as a second step.", add: "Add",
    security: "Sign-in and security",
  },
  menu: { account: "Account", settings: "Account settings", security: "Sign-in and security", language: "Language", signOut: "Sign out" },
  langName: { en: "English", ar: "\u0627\u0644\u0639\u0631\u0628\u064a\u0629" },
  state: {
    loading: "Loading", signedOut: "You were signed out", signedOutHint: "Sign in again to continue.", signIn: "Sign in",
    suspended: "Your account is suspended", suspendedHint: "Ask your administrator.",
    unknown: "Riwaq doesn\u2019t know this account yet", unknownHint: "If you have just accepted an invitation, try again in a moment. Otherwise ask your administrator.",
    removed: "This account was deleted", removedHint: "Ask your administrator.",
    notReady: "Riwaq Portal is starting", notReadyHint: "It is waiting for the directory. Try again in a moment.",
    offline: "No connection", offlineHint: "Check your network and try again.",
    error: "Something went wrong", errorHint: "Try again. If it keeps happening, tell your administrator.", retry: "Try again",
    notFound: "Page not found", notFoundHint: "There is nothing at this address.",
  },
};

const ar: Messages = {
  ui: uiMessages.ar,
  brand: "\u0631\u0650\u0648\u0627\u0642",
  title: "\u0628\u0648\u0627\u0628\u0629 \u0631\u0650\u0648\u0627\u0642",
  greeting: { morning: "\u0635\u0628\u0627\u062d \u0627\u0644\u062e\u064a\u0631\u060c {name}", afternoon: "\u0645\u0633\u0627\u0621 \u0627\u0644\u062e\u064a\u0631\u060c {name}", evening: "\u0645\u0633\u0627\u0621 \u0627\u0644\u062e\u064a\u0631\u060c {name}" },
  apps: { drive: "\u062f\u0631\u0627\u064a\u0641", meet: "الاجتماعات", portal: "\u0627\u0644\u0628\u0648\u0627\u0628\u0629", admin: "\u0644\u0648\u062d\u0629 \u0627\u0644\u0625\u062f\u0627\u0631\u0629" },
  about: { drive: "\u0627\u0644\u0645\u0644\u0641\u0627\u062a \u0648\u0627\u0644\u0645\u0634\u0627\u0631\u0643\u0629", meet: "الاجتماعات المرئية" },
  launcher: {
    label: "\u062a\u0637\u0628\u064a\u0642\u0627\u062a\u0643", notResponding: "\u0644\u0627 \u064a\u0633\u062a\u062c\u064a\u0628", maintenance: "\u0642\u064a\u062f \u0627\u0644\u0635\u064a\u0627\u0646\u0629",
    unavailableTitle: "{app} \u0644\u0627 \u064a\u0633\u062a\u062c\u064a\u0628", unavailableHint: "\u0645\u0644\u0641\u0627\u062a\u0643 \u0628\u0623\u0645\u0627\u0646. \u062d\u0627\u0648\u0644 \u0645\u0631\u0629 \u0623\u062e\u0631\u0649 \u0628\u0639\u062f \u0644\u062d\u0638\u0627\u062a.", tryAgain: "\u062d\u0627\u0648\u0644 \u0645\u0631\u0629 \u0623\u062e\u0631\u0649",
  },
  empty: { title: "\u0644\u0627 \u062a\u0648\u062c\u062f \u062a\u0637\u0628\u064a\u0642\u0627\u062a \u0628\u0639\u062f", hint: "\u062d\u0633\u0627\u0628\u0643 \u064a\u0639\u0645\u0644\u060c \u0644\u0643\u0646 \u0644\u0645 \u064a\u064f\u0645\u0646\u062d \u0644\u0643 \u0623\u064a \u062a\u0637\u0628\u064a\u0642 \u0628\u0639\u062f. \u0627\u0637\u0644\u0628 \u0630\u0644\u0643 \u0645\u0646 \u0627\u0644\u0645\u0633\u0624\u0648\u0644." },
  opening: { title: "\u062c\u0627\u0631\u064d \u0641\u062a\u062d {app}", progress: "\u062c\u0627\u0631\u064d \u0641\u062a\u062d {app}" },
  denied: {
    title: "\u0644\u0627 \u064a\u0645\u0643\u0646\u0643 \u0641\u062a\u062d {app}", ended: "\u0627\u0646\u062a\u0647\u0649 \u0648\u0635\u0648\u0644\u0643 \u0641\u064a {date}. \u0627\u0637\u0644\u0628 \u062a\u062c\u062f\u064a\u062f\u0647 \u0645\u0646 \u0627\u0644\u0645\u0633\u0624\u0648\u0644.",
    noAccess: "\u0644\u0645 \u064a\u064f\u0645\u0646\u062d \u0644\u0643 {app}. \u0627\u0637\u0644\u0628\u0647 \u0645\u0646 \u0627\u0644\u0645\u0633\u0624\u0648\u0644.", off: "{app} \u0645\u062a\u0648\u0642\u0641.", unknown: "\u0644\u0627 \u064a\u0648\u062c\u062f \u062a\u0637\u0628\u064a\u0642 \u0641\u064a \u0647\u0630\u0627 \u0627\u0644\u0639\u0646\u0648\u0627\u0646.",
    back: "\u0627\u0644\u0639\u0648\u062f\u0629 \u0625\u0644\u0649 \u0627\u0644\u0628\u0648\u0627\u0628\u0629",
  },
  maintenance: { title: "{app} \u0642\u064a\u062f \u0627\u0644\u0635\u064a\u0627\u0646\u0629", hint: "\u0644\u0627 \u064a\u0645\u0643\u0646 \u0641\u062a\u062d\u0647 \u062d\u062a\u0649 \u064a\u0646\u062a\u0647\u064a \u0627\u0644\u0639\u0645\u0644.", check: "\u062a\u062d\u0642\u0642 \u0645\u0631\u0629 \u0623\u062e\u0631\u0649" },
  unavailable: { title: "{app} \u0644\u0627 \u064a\u0633\u062a\u062c\u064a\u0628", hint: "\u0645\u0644\u0641\u0627\u062a\u0643 \u0628\u0623\u0645\u0627\u0646. \u062d\u0627\u0648\u0644 \u0645\u0631\u0629 \u0623\u062e\u0631\u0649 \u0628\u0639\u062f \u0644\u062d\u0638\u0627\u062a.", again: "حاول مرة أخرى بعد لحظات." },
  account: {
    title: "\u0625\u0639\u062f\u0627\u062f\u0627\u062a \u0627\u0644\u062d\u0633\u0627\u0628", name: "\u0627\u0644\u0627\u0633\u0645", email: "\u0627\u0644\u0628\u0631\u064a\u062f \u0627\u0644\u0625\u0644\u0643\u062a\u0631\u0648\u0646\u064a", managed: "\u064a\u062f\u064a\u0631 \u0627\u0644\u0645\u0633\u0624\u0648\u0644 \u0627\u0633\u0645\u0643 \u0648\u0628\u0631\u064a\u062f\u0643.",
    language: "\u0627\u0644\u0644\u063a\u0629", password: "\u0643\u0644\u0645\u0629 \u0627\u0644\u0645\u0631\u0648\u0631", passwordHint: "\u063a\u064a\u0651\u0631 \u0643\u0644\u0645\u0629 \u0627\u0644\u0645\u0631\u0648\u0631 \u0627\u0644\u062a\u064a \u062a\u062f\u062e\u0644 \u0628\u0647\u0627.", change: "\u062a\u063a\u064a\u064a\u0631",
    passwordDirectory: "\u064a\u062f\u064a\u0631 \u062f\u0644\u064a\u0644 \u0645\u0624\u0633\u0633\u062a\u0643 \u0643\u0644\u0645\u0629 \u0645\u0631\u0648\u0631\u0643. \u063a\u064a\u0651\u0631\u0647\u0627 \u0647\u0646\u0627\u0643.",
    twoStep: "\u0627\u0644\u062f\u062e\u0648\u0644 \u0628\u062e\u0637\u0648\u062a\u064a\u0646", twoStepHint: "\u0623\u0636\u0641 \u062a\u0637\u0628\u064a\u0642 \u0645\u0635\u0627\u062f\u0642\u0629 \u062e\u0637\u0648\u0629\u064b \u062b\u0627\u0646\u064a\u0629.", add: "\u0625\u0636\u0627\u0641\u0629",
    security: "\u0627\u0644\u062f\u062e\u0648\u0644 \u0648\u0627\u0644\u0623\u0645\u0627\u0646",
  },
  menu: { account: "\u0627\u0644\u062d\u0633\u0627\u0628", settings: "\u0625\u0639\u062f\u0627\u062f\u0627\u062a \u0627\u0644\u062d\u0633\u0627\u0628", security: "\u0627\u0644\u062f\u062e\u0648\u0644 \u0648\u0627\u0644\u0623\u0645\u0627\u0646", language: "\u0627\u0644\u0644\u063a\u0629", signOut: "\u062a\u0633\u062c\u064a\u0644 \u0627\u0644\u062e\u0631\u0648\u062c" },
  langName: { en: "English", ar: "\u0627\u0644\u0639\u0631\u0628\u064a\u0629" },
  state: {
    loading: "\u062c\u0627\u0631\u064d \u0627\u0644\u062a\u062d\u0645\u064a\u0644", signedOut: "\u062a\u0645 \u062a\u0633\u062c\u064a\u0644 \u062e\u0631\u0648\u062c\u0643", signedOutHint: "\u0633\u062c\u0651\u0644 \u0627\u0644\u062f\u062e\u0648\u0644 \u0645\u0631\u0629 \u0623\u062e\u0631\u0649 \u0644\u0644\u0645\u062a\u0627\u0628\u0639\u0629.", signIn: "\u062a\u0633\u062c\u064a\u0644 \u0627\u0644\u062f\u062e\u0648\u0644",
    suspended: "\u062d\u0633\u0627\u0628\u0643 \u0645\u0648\u0642\u0648\u0641", suspendedHint: "\u062a\u0648\u0627\u0635\u0644 \u0645\u0639 \u0627\u0644\u0645\u0633\u0624\u0648\u0644.",
    unknown: "\u0644\u0627 \u064a\u0639\u0631\u0641 \u0631\u0650\u0648\u0627\u0642 \u0647\u0630\u0627 \u0627\u0644\u062d\u0633\u0627\u0628 \u0628\u0639\u062f", unknownHint: "\u0625\u0630\u0627 \u0643\u0646\u062a \u0642\u062f \u0642\u0628\u0644\u062a \u062f\u0639\u0648\u0629 \u0644\u0644\u062a\u0648\u060c \u0641\u062d\u0627\u0648\u0644 \u0645\u0631\u0629 \u0623\u062e\u0631\u0649 \u0628\u0639\u062f \u0644\u062d\u0638\u0627\u062a. \u0648\u0625\u0644\u0627 \u0641\u062a\u0648\u0627\u0635\u0644 \u0645\u0639 \u0627\u0644\u0645\u0633\u0624\u0648\u0644.",
    removed: "\u062d\u064f\u0630\u0641 \u0647\u0630\u0627 \u0627\u0644\u062d\u0633\u0627\u0628", removedHint: "\u062a\u0648\u0627\u0635\u0644 \u0645\u0639 \u0627\u0644\u0645\u0633\u0624\u0648\u0644.",
    notReady: "\u0628\u0648\u0627\u0628\u0629 \u0631\u0650\u0648\u0627\u0642 \u0642\u064a\u062f \u0627\u0644\u062a\u0634\u063a\u064a\u0644", notReadyHint: "\u062a\u0646\u062a\u0638\u0631 \u0627\u0644\u062f\u0644\u064a\u0644. \u062d\u0627\u0648\u0644 \u0645\u0631\u0629 \u0623\u062e\u0631\u0649 \u0628\u0639\u062f \u0644\u062d\u0638\u0627\u062a.",
    offline: "\u0644\u0627 \u064a\u0648\u062c\u062f \u0627\u062a\u0635\u0627\u0644", offlineHint: "\u062a\u062d\u0642\u0642 \u0645\u0646 \u0627\u0644\u0634\u0628\u0643\u0629 \u0648\u062d\u0627\u0648\u0644 \u0645\u0631\u0629 \u0623\u062e\u0631\u0649.",
    error: "\u062d\u062f\u062b \u062e\u0637\u0623", errorHint: "\u062d\u0627\u0648\u0644 \u0645\u0631\u0629 \u0623\u062e\u0631\u0649. \u0625\u0646 \u062a\u0643\u0631\u0631 \u0630\u0644\u0643\u060c \u0623\u0628\u0644\u063a \u0627\u0644\u0645\u0633\u0624\u0648\u0644.", retry: "\u062d\u0627\u0648\u0644 \u0645\u0631\u0629 \u0623\u062e\u0631\u0649",
    notFound: "\u0627\u0644\u0635\u0641\u062d\u0629 \u063a\u064a\u0631 \u0645\u0648\u062c\u0648\u062f\u0629", notFoundHint: "\u0644\u0627 \u064a\u0648\u062c\u062f \u0634\u064a\u0621 \u0641\u064a \u0647\u0630\u0627 \u0627\u0644\u0639\u0646\u0648\u0627\u0646.",
  },
};

export const messages: Record<Lang, Messages> = { en, ar };
