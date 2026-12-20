import { describe, expect, it } from "vitest";
import { daysLeft, shortName } from "../components/authority";

describe("certificate authorities", () => {
  it("names an authority by its common name, escaped commas included", () => {
    expect(shortName("CN=Wahat Root CA,O=Wahat Authority,C=OM")).toBe("Wahat Root CA");
    expect(shortName("O=Wahat,CN=Mail\\, Internal")).toBe("Mail, Internal");
    expect(shortName("O=No Common Name")).toBe("O=No Common Name");
  });
  it("warns 30 days ahead and says when it has expired", () => {
    const now = Date.parse("2026-12-20T00:00:00Z");
    expect(daysLeft({ notAfter: "2027-03-01T00:00:00Z" }, now)).toEqual({ days: 71, expired: false, soon: false });
    expect(daysLeft({ notAfter: "2027-01-10T00:00:00Z" }, now)).toEqual({ days: 21, expired: false, soon: true });
    expect(daysLeft({ notAfter: "2026-12-19T00:00:00Z" }, now).expired).toBe(true);
  });
});
