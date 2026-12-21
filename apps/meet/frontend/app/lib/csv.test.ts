import { expect, test } from "vitest";
import { toCsv } from "./csv";

test("writes a table that runs nothing in a spreadsheet", () => {
  expect(toCsv([["Name", "Joined"], ['Sara "S", A', "2026-12-21T10:00:00Z"]])).toBe('\uFEFFName,Joined\r\n"Sara ""S"", A",2026-12-21T10:00:00Z\r\n');
  expect(toCsv([["=1+1", "-2", "@x", "+3", "safe", "two\nlines"]])).toBe("\uFEFF'=1+1,'-2,'@x,'+3,safe,\"two\nlines\"\r\n");
});
