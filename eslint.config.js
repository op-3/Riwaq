// Frontend linting for every workspace (npm run lint). Type errors are TypeScript's (npm run typecheck); this adds
// the rules TypeScript does not check, chiefly React's rules of hooks.
import js from "@eslint/js";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";
import tseslint from "typescript-eslint";

export default tseslint.config(
  { ignores: ["**/build/**", "**/node_modules/**", "**/.react-router/**", "**/dist/**", "uiux/**", "launch-video/**", "test-results/**", ".dev/**", ".local/**"] },
  js.configs.recommended,
  tseslint.configs.recommended,
  {
    files: ["**/*.{ts,tsx}"],
    languageOptions: { globals: { ...globals.browser } },
    plugins: { "react-hooks": reactHooks },
    rules: {
      "react-hooks/rules-of-hooks": "error",
      "react-hooks/exhaustive-deps": "warn",
      // TypeScript already refuses unused names (noUnusedLocals, noUnusedParameters).
      "@typescript-eslint/no-unused-vars": "off",
    },
  },
  { files: ["infrastructure/keycloak/theme/**/*.js"], languageOptions: { globals: { ...globals.browser } } },
  { files: ["scripts/**/*.{js,mjs}", "**/*.config.{js,ts}", "tests/**/*.ts", "playwright.config.ts"], languageOptions: { globals: { ...globals.node } } },
  // Browser tests: run by Node, with functions that run inside the page.
  { files: ["tests/**/*.mjs"], languageOptions: { globals: { ...globals.node, ...globals.browser } } },
  // Playwright's fixtures end with a function called use, which is not React's.
  { files: ["tests/**/*.ts"], rules: { "react-hooks/rules-of-hooks": "off" } },
  { files: ["apps/meet/frontend/public/speech-worklet.js"], languageOptions: { globals: { ...globals.audioWorklet } } },
);
