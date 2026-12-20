import { expect, it } from "vitest";
import { changes } from "./changes";

it("lists only what differs", () => {
  expect(changes({ id: "1", name: "a", quota: null, on: false }, { id: "2", name: "b", quota: "", on: false })).toEqual([{ key: "name", before: "a", after: "b" }]);
  expect(changes(null, { name: "a", parentId: null })).toEqual([{ key: "name", before: null, after: "a" }]);
  expect(changes(null, null)).toEqual([]);
  expect(changes({ password: { history: 5, minLength: 12 } }, { password: { history: 0, minLength: 12 } })).toEqual([{ key: "password.history", before: "5", after: "0" }]);
});
