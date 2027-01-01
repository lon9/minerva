import { listDocs } from "@minerva/docs-content";
import { listOperatorDocs } from "@minerva/docs-content/operator";
import { ThemeProvider } from "@minerva/ui";
import { screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import DocsFeature from "./index";

vi.mock("@minerva/docs-content", () => ({
  listDocs: vi.fn(),
}));
vi.mock("@minerva/docs-content/operator", () => ({
  listOperatorDocs: vi.fn(),
}));

const tenantEntries = [
  {
    surface: "guide" as const,
    audience: "both" as const,
    title: "Getting started",
    loadBody: async () => "# Getting started",
  },
  {
    surface: "mcp" as const,
    audience: "tenant" as const,
    title: "project_create_project",
    loadBody: async () => "# project",
  },
];
const operatorEntries = [
  {
    surface: "cli-operator" as const,
    audience: "operator" as const,
    title: "minerva-operator bootstrap",
    loadBody: async () => "# bootstrap",
  },
];

function renderDocs(route = "/docs") {
  vi.mocked(listDocs).mockReturnValue(tenantEntries);
  vi.mocked(listOperatorDocs).mockReturnValue(operatorEntries);
  return renderFeature(
    <ThemeProvider>
      <Routes>
        <Route path="/docs/*" element={<DocsFeature />} />
      </Routes>
    </ThemeProvider>,
    { route },
  );
}

describe("DocsFeature (web/operator-console)", () => {
  it("links both the tenant and the operator-only entries under labeled sections", () => {
    renderDocs();
    const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

    expect(nav.getByRole("heading", { name: "Guides" })).toBeTruthy();
    expect(nav.getByRole("heading", { name: "CLI (minerva-operator)" })).toBeTruthy();
    expect(nav.getByRole("heading", { name: "MCP Tools" })).toBeTruthy();
    expect(nav.getByRole("link", { name: "Getting started" })).toBeTruthy();
    expect(nav.getByRole("link", { name: "minerva-operator bootstrap" })).toBeTruthy();
    expect(nav.getByRole("link", { name: "project_create_project" })).toBeTruthy();
  });

  it("opens an operator-only page from a shared URL", async () => {
    renderDocs("/docs/cli-operator/minerva-operator%20bootstrap");

    expect(await within(screen.getByRole("main")).findByRole("heading", { name: "bootstrap" })).toBeTruthy();
  });
});
