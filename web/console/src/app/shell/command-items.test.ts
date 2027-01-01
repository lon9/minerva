import type { NavItem } from "@minerva/shell";
import { describe, expect, it, vi } from "vitest";
import { buildCommandItems } from "./command-items";

const labels = {
  pages: "Pages",
  scopes: "Switch scope",
  organization: (name: string) => `Organization: ${name}`,
  project: (name: string) => `Project: ${name}`,
  environment: (name: string) => `Environment: ${name}`,
  resources: "Resources",
};

const pages: NavItem[] = [
  { id: "applications", labelKey: "nav.applications", to: "/o/a-1/p/b-2/e/c-3/applications" },
  { id: "audit", labelKey: "nav.audit", to: "/o/a-1/p/b-2/audit" },
];

function build(overrides: Partial<Parameters<typeof buildCommandItems>[0]> = {}) {
  const go = vi.fn();
  const items = buildCommandItems({
    pages,
    pageLabel: (item) => item.id.toUpperCase(),
    organizations: [],
    projects: [],
    environments: [],
    pathname: "/o/a-1/p/b-2/e/c-3/functions",
    organizationRoot: "/o/a-1",
    labels,
    go,
    ...overrides,
  });
  return { items, go };
}

describe("buildCommandItems", () => {
  it("lists every page under the Pages group and navigates on select", () => {
    const { items, go } = build();

    const audit = items.find((i) => i.id === "page:audit");
    expect(audit?.group).toBe("Pages");
    expect(audit?.label).toBe("AUDIT");
    audit?.onSelect();
    expect(go).toHaveBeenCalledWith("/o/a-1/p/b-2/audit");
  });

  it("offers organizations, projects and environments as scope switches", () => {
    const { items, go } = build({
      organizations: [{ id: "o2", name: "globex" }],
      projects: [{ id: "p2", name: "api" }],
      environments: [{ id: "e2", name: "dev" }],
    });

    const labelsById = Object.fromEntries(items.filter((i) => i.group === "Switch scope").map((i) => [i.id, i.label]));
    expect(labelsById).toEqual({
      "org:o2": "Organization: globex",
      "project:p2": "Project: api",
      "env:e2": "Environment: dev",
    });

    items.find((i) => i.id === "org:o2")?.onSelect();
    items.find((i) => i.id === "project:p2")?.onSelect();
    items.find((i) => i.id === "env:e2")?.onSelect();
    expect(go.mock.calls.map((c) => c[0])).toEqual([
      "/o/globex-o2",
      "/o/a-1/p/api-p2",
      "/o/a-1/p/b-2/e/dev-e2/functions",
    ]);
  });

  it("keeps ids unique so cmdk does not merge entries", () => {
    const { items } = build({
      organizations: [{ id: "x", name: "same" }],
      projects: [{ id: "x", name: "same" }],
      environments: [{ id: "x", name: "same" }],
    });

    expect(new Set(items.map((i) => i.id)).size).toBe(items.length);
  });

  it("makes names searchable alongside their kind", () => {
    const { items } = build({ environments: [{ id: "e2", name: "dev" }] });

    expect(items.find((i) => i.id === "env:e2")?.keywords).toContain("dev");
  });

  it("offers resources under their own group, searchable by name and kind", () => {
    const { items, go } = build({
      resources: [
        {
          id: "application:a1",
          label: "Application: web",
          keywords: ["web", "application"],
          to: "/o/a-1/p/b-2/e/c-3/applications/web-a1",
        },
      ],
    });

    const resource = items.find((i) => i.id === "application:a1");
    expect(resource?.group).toBe("Resources");
    expect(resource?.keywords).toEqual(["web", "application"]);
    resource?.onSelect();
    expect(go).toHaveBeenCalledWith("/o/a-1/p/b-2/e/c-3/applications/web-a1");
  });
});
