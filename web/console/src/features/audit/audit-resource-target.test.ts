import { describe, expect, it } from "vitest";
import { auditResourceTarget } from "./audit-resource-target";

const base = { projectId: "p-1", org: "acme-o1" };
const env = '{"environment_id":"e-1","display_name":"x"}';

describe("auditResourceTarget", () => {
  it("links Environment-scoped resources to their detail screens using metadata.environment_id", () => {
    const path = (resourceType: string, resourceId: string) =>
      auditResourceTarget({ ...base, resourceType, resourceId, metadata: env })?.path;

    expect(path("application", "app-1")).toBe("/o/acme-o1/p/p-1/e/e-1/applications/app-1");
    expect(path("function", "fn-1")).toBe("/o/acme-o1/p/p-1/e/e-1/functions/fn-1");
    expect(path("database", "db-1")).toBe("/o/acme-o1/p/p-1/e/e-1/databases/db-1");
    expect(path("build", "bld-1")).toBe("/o/acme-o1/p/p-1/e/e-1/builds");
    expect(path("release", "rel-1")).toBe("/o/acme-o1/p/p-1/e/e-1/releases");
  });

  it("returns null for an Environment-scoped resource whose metadata has no Environment", () => {
    expect(
      auditResourceTarget({ ...base, resourceType: "application", resourceId: "app-1", metadata: "{}" }),
    ).toBeNull();
    expect(
      auditResourceTarget({ ...base, resourceType: "application", resourceId: "app-1", metadata: "bad" }),
    ).toBeNull();
  });

  it("returns null for resource types without a screen, and without org or project", () => {
    expect(
      auditResourceTarget({ ...base, resourceType: "role_binding", resourceId: "rb-1", metadata: env }),
    ).toBeNull();
    expect(
      auditResourceTarget({ ...base, org: undefined, resourceType: "build", resourceId: "b", metadata: env }),
    ).toBeNull();
    expect(
      auditResourceTarget({ ...base, projectId: "", resourceType: "build", resourceId: "b", metadata: env }),
    ).toBeNull();
    expect(auditResourceTarget({ ...base, resourceType: "application", resourceId: "", metadata: env })).toBeNull();
  });
});
