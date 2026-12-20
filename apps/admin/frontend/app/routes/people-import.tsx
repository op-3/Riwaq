import { useRef, useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Badge, Button, ButtonLink, Card, Checkbox, Field, PageTitle, Select, Stepper, Table } from "@riwaq/ui";
import { Header } from "../components/header";
import { api } from "../lib/api";
import { parseCsv, saveCsv } from "../lib/csv";
import { useAction } from "../lib/use-action";

const FIELDS = ["email", "firstName", "lastName", "fullName", "jobTitle", "department"] as const;
type FieldName = (typeof FIELDS)[number];
type Mapping = Record<FieldName, number>; // column of the file, or -1
type Row = { row: number; email: string; firstName: string; lastName: string; jobTitle: string; department: string };
type Checked = { row: number; problems: Record<string, string> };
type Result = { rows: Checked[]; ready: number; imported: number };

const MAX_ROWS = 1000, MAX_BYTES = 512 * 1024, SHOWN = 100;
// Headings people use, without spaces, case or marks.
const GUESS: Record<FieldName, string[]> = {
  email: ["email", "emailaddress", "mail", "البريد", "البريدالالكتروني"], firstName: ["firstname", "first", "givenname", "الاسمالاول"], lastName: ["lastname", "last", "surname", "familyname", "اسمالعائله"],
  fullName: ["name", "fullname", "الاسم", "الاسمالكامل"], jobTitle: ["jobtitle", "title", "job", "position", "المسمىالوظيفي", "الوظيفه"], department: ["department", "dept", "الاداره", "القسم"],
};
const fold = (s: string) => s.normalize("NFKC").toLowerCase().replace(/[\u064B-\u065F\u0640\s_-]/g, "").replace(/[أإآ]/g, "ا").replace(/ة/g, "ه").replace(/ى/g, "ي");

export default function ImportPeople() {
  const { t, format } = useI18n();
  const input = useRef<HTMLInputElement>(null);
  const [step, setStep] = useState(0);
  const [table, setTable] = useState<string[][]>([]); // the file, heading row first
  const [fileName, setFileName] = useState("");
  const [fileError, setFileError] = useState("");
  const [map, setMap] = useState<Mapping>({ email: -1, firstName: -1, lastName: -1, fullName: -1, jobTitle: -1, department: -1 });
  const [result, setResult] = useState<Result | null>(null);
  const [invite, setInvite] = useState(false);
  const { busy, run, failure } = useAction("inline");

  const head = table[0] ?? [];
  const cellOf = (r: string[], f: FieldName) => (map[f] < 0 ? "" : r[map[f]] ?? "").trim();
  const rows: Row[] = table.slice(1).map((r, i) => {
    let firstName = cellOf(r, "firstName"), lastName = cellOf(r, "lastName");
    const full = cellOf(r, "fullName").split(/\s+/).filter(Boolean);
    if (!firstName && !lastName && full.length > 0) { firstName = full[0]!; lastName = full.slice(1).join(" "); }
    return { row: i + 2, email: cellOf(r, "email"), firstName, lastName, jobTitle: cellOf(r, "jobTitle"), department: cellOf(r, "department") };
  });
  const named = map.fullName >= 0 || (map.firstName >= 0 && map.lastName >= 0);

  const read = async (file: File | undefined) => {
    if (!file) return;
    setFileError("");
    if (file.size > MAX_BYTES) return setFileError(t("import.tooLarge"));
    let text: string;
    try { text = new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer()); } catch { return setFileError(t("import.notText")); }
    const parsed = parseCsv(text);
    if (parsed.length < 2) return setFileError(t("import.empty"));
    if (parsed.length - 1 > MAX_ROWS) return setFileError(t("import.tooMany", { count: MAX_ROWS }));
    const guess = {} as Mapping, taken = new Set<number>();
    for (const f of FIELDS) {
      const at = parsed[0]!.findIndex((h, i) => !taken.has(i) && GUESS[f].includes(fold(h)));
      guess[f] = at;
      if (at >= 0) taken.add(at);
    }
    setTable(parsed); setFileName(file.name); setMap(guess); setResult(null); setStep(1);
  };

  const check = async (commit: boolean) => {
    let got: Result | undefined;
    const ok = await run(async () => { got = await api.post<Result>("/people/import", { rows, commit, invite: commit && invite }); }, "");
    if (ok && got) { setResult(got); setStep(commit ? 3 : 2); }
  };

  const problems = result?.rows.filter((r) => Object.keys(r.problems).length > 0) ?? [];
  const byRow = new Map(rows.map((r) => [r.row, r]));
  const reason = (c: Checked) => Object.entries(c.problems).map(([field, code]) => t(`import.problem.${field}.${code}`)).join(" · ");
  // What needs fixing comes first: that is what the person has to read.
  const review = result ? [...problems, ...result.rows.filter((r) => Object.keys(r.problems).length === 0)].slice(0, SHOWN) : [];
  const downloadProblems = () => saveCsv("riwaq-import-to-fix.csv", [
    [t("import.row"), t("import.field.email"), t("import.field.firstName"), t("import.field.lastName"), t("import.field.jobTitle"), t("import.field.department"), t("import.result")],
    ...problems.map((c) => { const r = byRow.get(c.row)!; return [String(r.row), r.email, r.firstName, r.lastName, r.jobTitle, r.department, reason(c)]; }),
  ]);
  const template = () => saveCsv("riwaq-people.csv", [["Email", "First name", "Last name", "Job title", "Department"]]);

  return (
    <>
      <title>{`${t("import.title")} · Riwaq Admin`}</title>
      <Header><PageTitle title={t("import.title")} parent={{ to: "/people", label: t("people.title") }} /></Header>
      <div className="grid items-start gap-16 lg:grid-cols-[280px_minmax(0,1fr)]">
        <Card><Stepper steps={[t("import.upload"), t("import.match"), t("import.review"), t("import.import")]} current={step} /></Card>

        {step === 0 && (
          <Card title={t("import.upload")}>
            <div className="flex flex-col items-start gap-16">
              <p className="text-small text-muted">{t("import.uploadAbout", { count: MAX_ROWS })}</p>
              {fileError && <Alert tone="bad" title={fileError} />}
              <input ref={input} type="file" accept=".csv,text/csv,text/plain" className="sr-only" tabIndex={-1} aria-label={t("import.choose")}
                onChange={(e) => { void read(e.target.files?.[0]); e.target.value = ""; }} />
              <div className="flex flex-wrap gap-8">
                <Button icon="upload" onClick={() => input.current?.click()}>{t("import.choose")}</Button>
                <Button kind="secondary" icon="download" onClick={template}>{t("import.template")}</Button>
              </div>
            </div>
          </Card>
        )}

        {step === 1 && (
          <Card title={t("import.match")}>
            <div className="flex flex-col gap-16">
              <p className="text-small text-muted">{t("import.matchAbout", { name: fileName, count: rows.length })}</p>
              {failure}
              <div className="grid gap-16 md:grid-cols-2">
                {FIELDS.map((f) => (
                  <Field key={f} label={t(`import.field.${f}`)} hint={f === "fullName" ? t("import.fullNameHint") : f === "department" ? t("import.departmentHint") : undefined}>
                    <Select value={String(map[f])} onChange={(e) => setMap({ ...map, [f]: Number(e.target.value) })}
                      options={[{ value: "-1", label: t("import.notInFile") }, ...head.map((h, i) => ({ value: String(i), label: h || t("import.column", { count: i + 1 }) }))]} />
                  </Field>
                ))}
              </div>
              {(map.email < 0 || !named) && <Alert tone="info" title={t("import.needs")} />}
              <div className="flex flex-wrap justify-end gap-8">
                <Button kind="secondary" onClick={() => setStep(0)}>{t("import.back")}</Button>
                <Button loading={busy} disabled={map.email < 0 || !named} onClick={() => check(false)}>{t("import.check")}</Button>
              </div>
            </div>
          </Card>
        )}

        {step === 2 && result && (
          <Card title={t("import.reviewCount", { count: result.rows.length })} action={<span className="flex flex-wrap gap-8">
            <Badge tone="ok">{t("import.ready", { count: result.ready })}</Badge>
            {problems.length > 0 && <Badge tone="bad">{t("import.needFixing", { count: problems.length })}</Badge>}
          </span>}>
            <div className="flex flex-col gap-16">
              {failure}
              <Table label={t("import.review")} rows={review} rowKey={(c) => c.row}
                columns={[
                  { key: "row", header: t("import.row"), secondary: true, cell: (c) => format.number(c.row) },
                  { key: "name", header: t("import.name"), className: "max-md:w-full max-md:max-w-0", cell: (c) => {
                    const r = byRow.get(c.row)!, bad = Object.keys(c.problems).length > 0;
                    // Each line is cut at its own end but stands on the page's side. On phones the outcome moves under the name.
                    const line = "block truncate [html[dir=ltr]_&]:text-left [html[dir=rtl]_&]:text-right";
                    return <span className="block"><span dir="auto" className={line}>{`${r.firstName} ${r.lastName}`.trim() || "–"}</span>
                      <span dir="auto" className={`${line} text-caption text-muted md:hidden`}>{r.email}</span>
                      <span className={`block text-caption md:hidden ${bad ? "text-bad" : "text-ok"}`}>{bad ? reason(c) : t("import.readyOne")}</span></span>;
                  } },
                  { key: "email", header: t("import.field.email"), secondary: true, cell: (c) => <bdi>{byRow.get(c.row)!.email}</bdi> },
                  { key: "department", header: t("import.field.department"), secondary: true, cell: (c) => <bdi>{byRow.get(c.row)!.department}</bdi> },
                  { key: "result", header: t("import.result"), secondary: true, cell: (c) => (Object.keys(c.problems).length > 0 ? <Badge tone="bad">{reason(c)}</Badge> : <Badge tone="ok">{t("import.readyOne")}</Badge>) },
                ]} />
              {result.rows.length > SHOWN && <p className="text-small text-muted">{t("import.shown", { count: SHOWN, total: result.rows.length })}</p>}
              {result.ready > 0 && <Checkbox checked={invite} onChange={setInvite} label={t("import.invite")} />}
              <div className="flex flex-wrap items-center justify-between gap-8">
                <span>{problems.length > 0 && <Button kind="ghost" icon="download" onClick={downloadProblems}>{t("import.downloadRows", { count: problems.length })}</Button>}</span>
                <span className="flex flex-wrap gap-8">
                  <Button kind="secondary" onClick={() => setStep(1)}>{t("import.back")}</Button>
                  <Button loading={busy} disabled={result.ready === 0} onClick={() => check(true)}>{t("import.importCount", { count: result.ready })}</Button>
                </span>
              </div>
            </div>
          </Card>
        )}

        {step === 3 && result && (
          <Card title={t("import.done", { count: result.imported })}>
            <div className="flex flex-col items-start gap-16">
              <p className="text-small text-muted">{invite ? t("import.doneInvited") : t("import.doneNotInvited")}</p>
              {problems.length > 0 && <Alert tone="warn" title={t("import.leftOut", { count: problems.length })} action={<Button kind="secondary" icon="download" onClick={downloadProblems}>{t("import.downloadRows", { count: problems.length })}</Button>} />}
              <ButtonLink to="/people">{t("import.toPeople")}</ButtonLink>
            </div>
          </Card>
        )}
      </div>
    </>
  );
}
