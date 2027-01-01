import { flattenNavigation } from "@minerva/shell";
import { describe, expect, it } from "vitest";
import { OPERATOR_NAVIGATION } from "./nav-model";

describe("OPERATOR_NAVIGATION", () => {
  it("groups the pages as Overview, Access, Platform and Activity", () => {
    expect(OPERATOR_NAVIGATION.map((group) => group.id)).toEqual(["overview", "access", "platform", "activity"]);
  });

  it("links every page the router serves", () => {
    const paths = flattenNavigation(OPERATOR_NAVIGATION).map((item) => item.to);

    expect(paths).toEqual([
      "/",
      "/access-requests",
      "/operators",
      "/trusted-system-services",
      "/identity-providers",
      "/services/graph",
      "/clusters",
      "/project-deletions",
      "/orphaned-resources",
      "/custom-domains",
      "/manifest-templates",
      "/databases",
      "/usage",
      "/ai",
      "/audit",
      "/notifications",
    ]);
  });

  it("highlights the dashboard only on the exact root", () => {
    const dashboard = flattenNavigation(OPERATOR_NAVIGATION).find((item) => item.to === "/");

    expect(dashboard?.end).toBe(true);
  });

  it("gives every item a unique id and an operatorNav label key", () => {
    const items = flattenNavigation(OPERATOR_NAVIGATION);

    expect(new Set(items.map((item) => item.id)).size).toBe(items.length);
    expect(items.every((item) => item.labelKey.startsWith("operatorNav."))).toBe(true);
  });
});
