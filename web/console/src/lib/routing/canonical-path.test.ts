import { describe, expect, it } from "vitest";
import { replaceScopeSegment, switchEnvironmentPath } from "./canonical-path";

describe("replaceScopeSegment", () => {
  it("swaps one scope segment and keeps the rest", () => {
    expect(replaceScopeSegment("/o/a-1/p/b-2/e/c-3/applications", "p", "z-9")).toBe("/o/a-1/p/z-9/e/c-3/applications");
  });

  it("returns the path unchanged when the segment is absent", () => {
    expect(replaceScopeSegment("/o/a-1/members", "p", "z-9")).toBe("/o/a-1/members");
  });

  it("does not mistake a resource named like a scope key for the scope", () => {
    expect(replaceScopeSegment("/o/a-1/p/b-2/storage/e", "e", "z-9")).toBe("/o/a-1/p/b-2/storage/e");
  });
});

describe("switchEnvironmentPath", () => {
  const base = "/o/a-1/p/b-2";

  it("keeps the kind of resource page the user is on", () => {
    expect(switchEnvironmentPath(`${base}/e/old-3/functions`, "new-4")).toBe(`${base}/e/new-4/functions`);
  });

  it("drops anything below the list page, since ids do not carry across environments", () => {
    expect(switchEnvironmentPath(`${base}/e/old-3/applications/app-7/logs`, "new-4")).toBe(
      `${base}/e/new-4/applications`,
    );
  });

  it("opens Applications from an environment overview", () => {
    expect(switchEnvironmentPath(`${base}/e/old-3`, "new-4")).toBe(`${base}/e/new-4/applications`);
  });

  it("enters the environment from a project-level page", () => {
    expect(switchEnvironmentPath(`${base}/audit`, "new-4")).toBe(`${base}/e/new-4/applications`);
    expect(switchEnvironmentPath(base, "new-4")).toBe(`${base}/e/new-4/applications`);
  });
});
