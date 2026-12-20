import { expect, test } from "vitest";
import { parseCsv, toCsv } from "./csv";

test("reads what spreadsheets write", () => {
  expect(parseCsv('\uFEFFName,Email\r\n"Adel, Sara",sara@x.example\r\n\r\n  Lina , lina@x.example \r\n')).toEqual([["Name", "Email"], ["Adel, Sara", "sara@x.example"], ["Lina", "lina@x.example"]]);
  expect(parseCsv('a;b;c\n"say ""hi""";"two\nlines";')).toEqual([["a", "b", "c"], ['say "hi"', "two\nlines", ""]]);
  expect(parseCsv("الاسم\tالبريد\nسارة\tsara@x.example")).toEqual([["الاسم", "البريد"], ["سارة", "sara@x.example"]]);
  expect(parseCsv("")).toEqual([]);
  expect(parseCsv("one")).toEqual([["one"]]);
  expect(parseCsv('a,b\n" kept ",x')).toEqual([["a", "b"], [" kept ", "x"]]);
});

test("writes a file that reads back the same and runs nothing", () => {
  const rows = [["Row", "Name"], ["2", 'He said "no", twice'], ["3", "two\nlines"]];
  expect(parseCsv(toCsv(rows))).toEqual(rows);
  expect(toCsv([["=1+1", "-2", "@x", "+3", "safe"]])).toBe("\uFEFF'=1+1,'-2,'@x,'+3,safe\r\n");
});
