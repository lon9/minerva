import { describe, expect, it, vi } from "vitest";
import { buildCommandItems } from "./command-items";

const labels = { pages: "Pages", resources: "Resources" };

describe("buildCommandItems", () => {
  it("offers every page of the navigation under the pages group and opens it on select", () => {
    // Arrange
    const go = vi.fn();
    const items = buildCommandItems({
      pages: [{ id: "audit", labelKey: "operatorNav.audit", to: "/audit" }],
      pageLabel: (page) => `label:${page.labelKey}`,
      resources: [],
      labels,
      go,
    });

    // Act
    items[0]?.onSelect();

    // Assert
    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({ id: "page:audit", label: "label:operatorNav.audit", group: "Pages" });
    expect(go).toHaveBeenCalledWith("/audit");
  });

  it("lists resources after the pages under the resources group and opens their route on select", () => {
    // Arrange
    const go = vi.fn();
    const items = buildCommandItems({
      pages: [{ id: "usage", labelKey: "operatorNav.usage", to: "/usage" }],
      pageLabel: () => "Usage",
      resources: [
        { id: "project-deletion:p1", label: "Project Deletions: web", keywords: ["web"], to: "/project-deletions/p1" },
      ],
      labels,
      go,
    });

    // Act
    items[1]?.onSelect();

    // Assert
    expect(items.map((item) => item.id)).toEqual(["page:usage", "project-deletion:p1"]);
    expect(items[1]).toMatchObject({ group: "Resources", keywords: ["web"] });
    expect(go).toHaveBeenCalledWith("/project-deletions/p1");
  });
});
