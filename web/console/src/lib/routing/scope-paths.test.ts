import { describe, expect, it } from "vitest";
import { buildScopePaths } from "./scope-paths";

describe("buildScopePaths", () => {
  it("builds organization, project and environment paths from the current params", () => {
    const paths = buildScopePaths({ org: "acme-o1", project: "web-p1", env: "prod-e1" });

    expect(paths.organization("members")).toBe("/o/acme-o1/members");
    expect(paths.project("iam/roles")).toBe("/o/acme-o1/p/web-p1/iam/roles");
    expect(paths.environment("applications")).toBe("/o/acme-o1/p/web-p1/e/prod-e1/applications");
  });

  it("returns the scope root when no sub-path is given", () => {
    const paths = buildScopePaths({ org: "acme-o1", project: "web-p1", env: "prod-e1" });

    expect(paths.organization()).toBe("/o/acme-o1");
    expect(paths.project()).toBe("/o/acme-o1/p/web-p1");
    expect(paths.environment()).toBe("/o/acme-o1/p/web-p1/e/prod-e1");
  });

  it("falls back to the root of the nearest scope that exists", () => {
    expect(buildScopePaths({ org: "acme-o1" }).project("audit")).toBe("/o/acme-o1");
    expect(buildScopePaths({ org: "acme-o1", project: "web-p1" }).environment("builds")).toBe("/o/acme-o1/p/web-p1");
    expect(buildScopePaths({}).organization("members")).toBe("/o");
  });

  it("tolerates leading slashes in sub-paths", () => {
    expect(buildScopePaths({ org: "acme-o1" }).organization("/members")).toBe("/o/acme-o1/members");
  });
});
