import { beforeEach, describe, expect, it } from "vitest";
import {
  forgetLastScope,
  readLastEnvironment,
  readLastScope,
  rememberLastEnvironment,
  rememberLastScope,
} from "./last-scope";

describe("last scope", () => {
  beforeEach(() => window.localStorage.clear());

  it("round-trips the organization and project params", () => {
    rememberLastScope({ org: "acme-o1", project: "web-p1" });

    expect(readLastScope()).toEqual({ org: "acme-o1", project: "web-p1" });
  });

  it("remembers an organization without a project", () => {
    rememberLastScope({ org: "acme-o1" });

    expect(readLastScope()).toEqual({ org: "acme-o1" });
  });

  it("returns null when nothing was remembered", () => {
    expect(readLastScope()).toBeNull();
  });

  it("ignores corrupt stored values", () => {
    window.localStorage.setItem("minerva.lastScope", "{not json");
    expect(readLastScope()).toBeNull();

    window.localStorage.setItem("minerva.lastScope", JSON.stringify({ org: 5 }));
    expect(readLastScope()).toBeNull();
  });

  it("forgets the remembered scope", () => {
    rememberLastScope({ org: "acme-o1" });

    forgetLastScope();

    expect(readLastScope()).toBeNull();
  });

  it("remembers the last environment per project", () => {
    rememberLastScope({ org: "acme-o1", project: "web-p1" });
    rememberLastEnvironment("p1", "prod-e1");
    rememberLastEnvironment("p2", "dev-e2");

    expect(readLastEnvironment("p1")).toBe("prod-e1");
    expect(readLastEnvironment("p2")).toBe("dev-e2");
    expect(readLastEnvironment("p3")).toBeNull();
  });
});
