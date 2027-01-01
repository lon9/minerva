import { describe, expect, it } from "vitest";
import { listDocs } from "./index";
import { listOperatorDocs } from "./operator";

describe("listDocs", () => {
  const entries = listDocs();

  it("includes the generated API reference as a single audience:both entry", async () => {
    const api = entries.filter((e) => e.surface === "api");
    expect(api.length).toBe(1);
    expect(api[0].audience).toBe("both");
    expect(await api[0].loadBody()).toContain("CreateProjectRequest");
  });

  it("includes one audience:both entry per generated tenant CLI (minerva) markdown file", async () => {
    const cli = entries.filter((e) => e.surface === "cli");
    expect(cli.length).toBeGreaterThan(1);
    for (const e of cli) {
      expect(e.audience).toBe("both");
    }
    const bodies = await Promise.all(cli.map((e) => e.loadBody()));
    expect(bodies.some((body) => body.includes("minerva"))).toBe(true);
  });

  it("includes one audience:both entry per generated sdk/go package doc", () => {
    const sdk = entries.filter((e) => e.surface === "sdk");
    expect(sdk.length).toBeGreaterThan(1);
    for (const e of sdk) {
      expect(e.audience).toBe("both");
    }
  });

  it("includes one entry per handwritten content/*.md guide, audience:both", () => {
    const guides = entries.filter((e) => e.surface === "guide");
    expect(guides.map((e) => e.title).sort()).toEqual([
      "audit-archive-verification",
      "getting-started-tenant",
      "kv-store",
      "notification-destinations",
      "sdk-python",
      "sdk-typescript",
      "secrets",
      "things-to-know",
      "volumes",
    ]);
    for (const e of guides) {
      expect(e.audience).toBe("both");
    }
  });

  it("lists only tenant MCP tools", () => {
    const mcp = entries.filter((e) => e.surface === "mcp");
    expect(mcp.length).toBeGreaterThan(1);
    for (const e of mcp) {
      expect(e.audience).toBe("tenant");
    }
    expect(mcp.some((e) => e.title === "project_create_project")).toBe(true);
    expect(mcp.some((e) => e.title === "iam_platform_admin_who_am_i")).toBe(false);
  });

  it("loads each entry's body on demand instead of carrying it in the listing", async () => {
    const mcpTool = entries.find((e) => e.surface === "mcp" && e.title === "project_create_project");
    const guide = entries.find((e) => e.surface === "guide");

    expect(typeof guide?.loadBody).toBe("function");
    expect(await mcpTool?.loadBody()).toContain("## Input schema");
    expect(entries.every((e) => !("body" in e))).toBe(true);
  });
});

// The tenant Web Console bundles only what listDocs() can reach, so operator content must not be
// reachable from it at all (hiding it in the UI would still ship it to every tenant).
describe("listDocs (tenant)", () => {
  const entries = listDocs();

  it("never contains operator-only content", async () => {
    expect(entries.every((e) => e.audience !== "operator")).toBe(true);
    expect(entries.some((e) => e.surface === "cli-operator")).toBe(false);
    expect(entries.some((e) => e.title === "getting-started-operator")).toBe(false);
    expect(entries.some((e) => e.surface === "sdk" && /platform|operator/.test(e.title))).toBe(false);

    const api = entries.find((e) => e.surface === "api");
    expect(await api?.loadBody()).not.toMatch(/^### \w*PlatformAdminService$/m);
  });
});

describe("listOperatorDocs", () => {
  const entries = listOperatorDocs();

  it("contains only audience:operator entries", () => {
    expect(entries.length).toBeGreaterThan(0);
    expect(entries.every((e) => e.audience === "operator")).toBe(true);
  });

  it("includes the operator CLI, guide, API reference, SDK packages and MCP tools", async () => {
    expect(entries.filter((e) => e.surface === "cli-operator").length).toBeGreaterThan(1);
    expect(entries.some((e) => e.surface === "guide" && e.title === "getting-started-operator")).toBe(true);
    expect(entries.some((e) => e.surface === "sdk" && e.title === "platformadmin")).toBe(true);
    expect(entries.some((e) => e.surface === "mcp" && e.title === "iam_platform_admin_who_am_i")).toBe(true);
    expect(entries.some((e) => e.surface === "mcp" && e.title === "project_create_project")).toBe(false);

    const api = entries.find((e) => e.surface === "api");
    expect(await api?.loadBody()).toContain("IamPlatformAdminService");
  });
});
