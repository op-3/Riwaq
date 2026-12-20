import { describe, expect, it } from "vitest";
import { buckets, hidePersonal, matches, parse, render } from "./logs";

const at = "2026-12-20T09:41:06.871Z";
const line = (text: string) => ({ at, stream: "stdout" as const, text });

describe("parse", () => {
  it("reads slog and Caddy JSON lines", () => {
    const e = parse("admin", line('{"time":"x","level":"WARN","msg":"slow request","path":"/api","ms":812}'));
    expect(e).toMatchObject({ level: "warn", message: "slow request  path=/api  ms=812" });
    expect(parse("caddy", line('{"level":"error","ts":1,"logger":"http","msg":"dial failed"}')).level).toBe("error");
  });
  it("reads the level word of text lines", () => {
    expect(parse("keycloak", line("2026-12-20 09:41:06,871 ERROR [org.keycloak] failed")).level).toBe("error");
    expect(parse("postgres", line("2026-12-20 09:41:06.871 UTC [1] WARNING:  could not")).level).toBe("warn");
    expect(parse("postgres", line("2026-12-20 09:41:06.871 UTC [1] LOG:  checkpoint complete")).level).toBe("info");
  });
  it("guesses nothing when a line names no level", () => {
    expect(parse("valkey", line("Ready to accept connections tcp")).level).toBeNull();
    expect(parse("admin", line("{not json")).level).toBeNull();
    expect(parse("x", line("an INFORMATION leaflet")).level).toBeNull();
  });
});

describe("export", () => {
  it("hides e-mail and IP addresses", () => {
    expect(hidePersonal("user=omar@wahat.example from 10.1.2.3 and fe80::1:2")).toBe("user=[email] from [ip] and [ip]");
    expect(hidePersonal("at 09:41:06.871 from 2001:db8:0:0:0:0:2:1")).toBe("at 09:41:06.871 from [ip]");
  });
  it("keeps CSV cells from running as formulas", () => {
    const out = render([parse("admin", line('=HYPERLINK("x")'))], "csv", false);
    expect(out.split("\r\n")[1]).toBe(`${at},admin,,"'=HYPERLINK(""x"")"`);
  });
  it("writes one JSON object per line", () => {
    const out = render([parse("admin", line("ERROR mail to a@b.example failed"))], "json", true);
    expect(JSON.parse(out.trim())).toEqual({ at, service: "admin", level: "error", line: "ERROR mail to [email] failed" });
  });
});

describe("search and buckets", () => {
  it("needs every word", () => {
    const e = parse("drive", line("upload failed for part 3"));
    expect(matches(e, "drive failed")).toBe(true);
    expect(matches(e, "drive admin")).toBe(false);
  });
  it("counts per slice with the worst level", () => {
    const from = new Date(at).getTime() - 1000, to = from + 4000;
    const b = buckets([parse("a", line("INFO x")), parse("a", line("ERROR y"))], from, to, 4);
    // Both lines are 1 s into a 4 s span: the second of four slices.
    expect(b.map((x) => x.count)).toEqual([0, 2, 0, 0]);
    expect(b[1]?.worst).toBe("error");
  });
});
