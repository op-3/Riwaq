import { expect, test } from "vitest";
import type { Messages } from "@riwaq/i18n";
import { messages } from "./messages";

/** "a.b.c" to the set of {placeholders} in the text. Plural forms differ between languages, so they count as one entry. */
function shape(node: Messages, path = ""): Record<string, string> {
  return Object.entries(node).reduce<Record<string, string>>((all, [key, value]) => {
    const at = path ? `${path}.${key}` : key;
    if (typeof value === "string") all[at] = [...new Set(value.match(/\{\w+\}/g))].sort().join();
    else if ("other" in value) all[at] = "plural";
    else Object.assign(all, shape(value, at));
    return all;
  }, {});
}

test("both languages have the same keys and placeholders", () => {
  expect(shape(messages.ar)).toEqual(shape(messages.en));
});
