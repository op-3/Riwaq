import { expect, it } from "vitest";
import { isEmail, readEmails } from "./emails";

it("reads addresses from a pasted list", () => {
  expect(readEmails('Dana Khoury <Dana@x.example>; "huda@x.example",\n huda@x.example ، omar@x.example')).toEqual(["dana@x.example", "huda@x.example", "omar@x.example"]);
  expect(readEmails("reem")).toEqual(["reem"]);
  expect(readEmails("  ")).toEqual([]);
});

it("marks incomplete addresses", () => {
  expect(["a@x.example", "reem@wahat", "reem", "a@x.", "@x.example"].map(isEmail)).toEqual([true, false, false, false, false]);
});
