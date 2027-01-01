import { type DocEntry, listDocs } from "@minerva/docs-content";
import { ThemeProvider } from "@minerva/ui";
import { screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import DocsFeature from "./index";

vi.mock("@minerva/docs-content", () => ({
  listDocs: vi.fn(),
}));

const entries: DocEntry[] = [
  { surface: "guide", audience: "both", title: "Getting started", loadBody: async () => "# Getting started" },
  {
    surface: "mcp",
    audience: "tenant",
    title: "project_create_project",
    loadBody: async () => "# project_create_project",
  },
];

function renderDocs(route = "/docs") {
  return renderFeature(
    <ThemeProvider>
      <Routes>
        <Route path="/docs/*" element={<DocsFeature />} />
      </Routes>
    </ThemeProvider>,
    { route },
  );
}

describe("DocsFeature (web/console)", () => {
  it("lists the entries from listDocs() as links", () => {
    vi.mocked(listDocs).mockReturnValue(entries);

    renderDocs();
    const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

    expect(nav.getByRole("link", { name: "Getting started" })).toBeTruthy();
    expect(nav.getByRole("link", { name: "project_create_project" })).toBeTruthy();
  });

  it("does not open an operator-only page from a URL", () => {
    vi.mocked(listDocs).mockReturnValue(entries);

    renderDocs("/docs/cli-operator/minerva-operator%20bootstrap");

    expect(within(screen.getByRole("main")).getByText("This page does not exist")).toBeTruthy();
  });
});
