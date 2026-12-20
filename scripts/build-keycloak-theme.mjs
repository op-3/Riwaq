// Copies fonts, artwork and icons into the Keycloak theme and writes the design tokens as plain CSS.
// The copies are ignored by Git. The Keycloak image and scripts/dev.sh run this first.
import { copyFileSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { join } from "node:path";

const root = fileURLToPath(new URL("../", import.meta.url));
const theme = join(root, "infrastructure/keycloak/theme/riwaq"), out = join(theme, "login/resources"), assets = join(root, "packages/assets");
mkdirSync(join(out, "css"), { recursive: true });
mkdirSync(join(out, "img"), { recursive: true });

const tokens = readFileSync(join(root, "packages/design-tokens/theme.css"), "utf8").match(/@theme \{([\s\S]*?)\n\}/)[1]
  .split("\n").filter((l) => /^\s*--[a-z0-9-]+: (?!initial)/.test(l)).join("\n");
writeFileSync(join(out, "css/tokens.css"), `/* Generated from packages/design-tokens, do not edit. */\n:root {\n${tokens}\n}\n`);

for (const f of readdirSync(join(assets, "fonts"))) copyFileSync(join(assets, "fonts", f), join(out, "css", f));
copyFileSync(join(assets, "brand/logo/riwaq-mark-dark.svg"), join(out, "img/riwaq-mark-dark.svg"));
for (const f of ["arcade-tall.svg", "arcade-wide.svg"]) copyFileSync(join(assets, "brand/artwork", f), join(out, "img", f));

// Only the icons that the templates name.
const used = new Set();
const walk = (dir) => { for (const e of readdirSync(dir, { withFileTypes: true })) { const p = join(dir, e.name); if (e.isDirectory()) walk(p); else if (/\.(ftl|js|properties)$/.test(e.name)) for (const m of readFileSync(p, "utf8").matchAll(/\bi-([a-z][a-z0-9-]+)/g)) used.add(m[1]); } };
walk(join(theme, "login"));
const css = [".i { display: inline-block; flex: none; width: 18px; height: 18px; background: currentColor; mask: var(--icon) center / contain no-repeat; }"];
for (const name of [...used].sort()) {
  const svg = readFileSync(join(assets, "icons", `${name}.svg`), "utf8").replace(/<!--[\s\S]*?-->/g, "").replace(/\s+/g, " ").trim();
  css.push(`.i-${name} { --icon: url("data:image/svg+xml,${encodeURIComponent(svg).replace(/%20/g, " ").replace(/%3D/g, "=").replace(/%3A/g, ":").replace(/%2F/g, "/").replace(/%22/g, "'")}"); }`);
}
writeFileSync(join(out, "css/icons.css"), `/* Lucide, ISC and MIT. Generated, do not edit. */\n${css.join("\n")}\n`);
writeFileSync(join(out, "img/check.svg"), readFileSync(join(assets, "icons/check.svg"), "utf8").replace(/currentColor/g, "#ffffff"));
console.log(`Keycloak theme: ${used.size} icons`);
