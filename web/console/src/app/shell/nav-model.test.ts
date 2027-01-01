import { flattenNavigation } from "@minerva/shell";
import { describe, expect, it } from "vitest";
import { buildScopePaths } from "../../lib/routing/scope-paths";
import { buildNavigation } from "./nav-model";

const ORG = "acme-o1";
const PROJECT = "web-p1";
const ENV = "prod-e1";

const ids = (groups: ReturnType<typeof buildNavigation>) => groups.map((g) => g.id);

describe("buildNavigation", () => {
  it("is empty before an organization is chosen", () => {
    expect(buildNavigation(buildScopePaths({}), { hasProject: false, environmentParam: null })).toEqual([]);
  });

  it("offers only organization pages at organization level", () => {
    const groups = buildNavigation(buildScopePaths({ org: ORG }), { hasProject: false, environmentParam: null });

    expect(ids(groups)).toEqual(["organization"]);
    expect(flattenNavigation(groups).map((i) => i.to)).toEqual([`/o/${ORG}`, `/o/${ORG}/members`, `/o/${ORG}/ai`]);
  });

  it("groups project pages as Compute/Data/Messaging/Access/Observability/Settings", () => {
    const groups = buildNavigation(buildScopePaths({ org: ORG, project: PROJECT }), {
      hasProject: true,
      environmentParam: ENV,
    });

    expect(ids(groups)).toEqual(["overview", "compute", "data", "messaging", "access", "observability", "settings"]);
  });

  it("links environment-scoped pages through the current environment", () => {
    const groups = buildNavigation(buildScopePaths({ org: ORG, project: PROJECT, env: ENV }), {
      hasProject: true,
      environmentParam: ENV,
    });
    const byId = Object.fromEntries(flattenNavigation(groups).map((i) => [i.id, i.to]));

    expect(byId.applications).toBe(`/o/${ORG}/p/${PROJECT}/e/${ENV}/applications`);
    expect(byId.databases).toBe(`/o/${ORG}/p/${PROJECT}/e/${ENV}/databases`);
    expect(byId.storage).toBe(`/o/${ORG}/p/${PROJECT}/storage`);
    expect(byId.roles).toBe(`/o/${ORG}/p/${PROJECT}/iam/roles`);
  });

  it("uses the remembered environment when the URL has none", () => {
    const groups = buildNavigation(buildScopePaths({ org: ORG, project: PROJECT }), {
      hasProject: true,
      environmentParam: "dev-e9",
    });

    expect(flattenNavigation(groups).find((i) => i.id === "functions")?.to).toBe(
      `/o/${ORG}/p/${PROJECT}/e/dev-e9/functions`,
    );
  });

  it("links environment-scoped pages to their own no-environment page while the project has none", () => {
    const groups = buildNavigation(buildScopePaths({ org: ORG, project: PROJECT }), {
      hasProject: true,
      environmentParam: null,
    });
    const applications = flattenNavigation(groups).find((i) => i.id === "applications");

    expect(applications?.to).toBe(`/o/${ORG}/p/${PROJECT}/no-environment/applications`);
  });

  it("marks environment-scoped pages and puts Environments under Overview", () => {
    const groups = buildNavigation(buildScopePaths({ org: ORG, project: PROJECT }), {
      hasProject: true,
      environmentParam: ENV,
    });
    const items = flattenNavigation(groups);

    expect(items.filter((i) => i.environmentScoped).map((i) => i.id)).toEqual([
      "applications",
      "functions",
      "jobs",
      "workspaces",
      "builds",
      "releases",
      "configs",
      "gitCredentials",
      "databases",
      "kv",
      "volumes",
    ]);
    expect(groups.find((g) => g.id === "overview")?.items.map((i) => i.id)).toEqual([
      "dashboard",
      "environments",
      "tasks",
    ]);
  });

  it("has unique item ids and every label key under nav.*", () => {
    const items = flattenNavigation(
      buildNavigation(buildScopePaths({ org: ORG, project: PROJECT }), { hasProject: true, environmentParam: ENV }),
    );

    expect(new Set(items.map((i) => i.id)).size).toBe(items.length);
    expect(items.every((i) => i.labelKey.startsWith("nav."))).toBe(true);
  });

  it("lists the manifest page only where the deployment has the manifest service", () => {
    const ids = (hasManifest: boolean) =>
      buildNavigation(buildScopePaths({ org: ORG, project: PROJECT }), {
        hasProject: true,
        environmentParam: null,
        hasManifest,
      }).flatMap((g) => g.items.map((i) => i.id));

    expect(ids(true)).toContain("manifests");
    expect(ids(false)).not.toContain("manifests");
  });
});
