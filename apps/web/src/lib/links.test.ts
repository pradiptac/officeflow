import { describe, expect, it } from "vitest";
import { dayFromNow, describeLink } from "./links";
import type { OutsideLink } from "./types";

const link: OutsideLink = {
  id: "1", name: "", version: 2, password: false, emails: [], can_download: true, expires_at: "", max_loads: null, loads: 0, visits: 0, last_visit: null,
  created_by: { id: "1", name: "Ada" }, created_at: "", problem: "",
};

describe("describeLink", () => {
  it("names version, people and limit", () => {
    expect(describeLink(link)).toBe("Version 2, for everyone who has the link");
    expect(describeLink({ ...link, version: null, password: true, max_loads: 3, loads: 1 })).toBe("Always the newest version, with a password, loaded by 1 of 3 visitors");
    expect(describeLink({ ...link, can_download: false, max_loads: 3 })).toBe("Version 2, only for reading, for everyone who has the link, read by 0 of 3 visitors");
    expect(describeLink({ ...link, emails: ["a@b.example", "c@d.example"] })).toBe("Version 2, code by email to a@b.example, c@d.example");
  });
});

describe("dayFromNow", () => {
  it("counts days, also into the next year", () => {
    expect(dayFromNow(0, new Date(2026, 0, 5, 23, 59))).toBe("2026-01-05");
    expect(dayFromNow(14, new Date(2026, 11, 25))).toBe("2027-01-08");
  });
});
