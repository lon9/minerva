import { useAuth } from "@minerva/auth";
import { listDocs } from "@minerva/docs-content";
import { initializeI18n } from "@minerva/i18n";
import { ThemeProvider } from "@minerva/ui";
import { render, screen, waitFor } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { routes } from "./router";

initializeI18n();

vi.mock("@minerva/auth", () => ({
  useAuth: vi.fn(),
  // The guard itself is covered in packages/auth; these tests only assert
  // which routes sit outside it and which inside.
  RequireAuth: ({ children }: { children: unknown }) => children,
}));

vi.mock("@minerva/docs-content", () => ({
  listDocs: vi.fn(() => []),
}));
vi.mock("@minerva/docs-content/operator", () => ({
  listOperatorDocs: vi.fn(() => []),
}));

describe("router: /docs/*", () => {
  beforeEach(() => {
    vi.mocked(useAuth).mockReset();
    vi.mocked(useAuth).mockReturnValue({ isAuthenticated: false } as any);
    vi.mocked(listDocs).mockReturnValue([
      { surface: "guide", audience: "both", title: "Getting started", loadBody: async () => "# Getting started" },
    ]);
  });

  it("renders the docs portal for an unauthenticated visitor, without redirecting to /login", async () => {
    const router = createMemoryRouter(routes, { initialEntries: ["/docs"] });

    render(
      <ThemeProvider>
        <RouterProvider router={router} />
      </ThemeProvider>,
    );

    await waitFor(() => expect(screen.getByText("minerva docs")).toBeTruthy());
    expect(screen.queryByText(/sign in/i)).toBeNull();
  });
});

describe("router: project deletion routes", () => {
  // Operator-only screens live under the RequireAuth > RequireOperator > AppShell
  // chain (routes[0]); a route added as a top-level sibling would skip the guard.
  const shellChildPaths = (routes[0].children?.[0].children ?? []).map((route) => route.path);

  it("registers the list and detail screens inside the operator-guarded shell", () => {
    expect(shellChildPaths).toContain("project-deletions");
    expect(shellChildPaths).toContain("project-deletions/:projectId");
  });

  it("registers the service graph inside the operator-guarded shell", () => {
    expect(shellChildPaths).toContain("services/graph");
  });

  it("registers the orphaned resources report inside the operator-guarded shell", () => {
    expect(shellChildPaths).toContain("orphaned-resources");
  });

  it("registers the custom domains screen inside the operator-guarded shell", () => {
    expect(shellChildPaths).toContain("custom-domains");
  });

  it("registers the databases screen inside the operator-guarded shell", () => {
    expect(shellChildPaths).toContain("databases");
  });

  it("registers the usage screen inside the operator-guarded shell", () => {
    expect(shellChildPaths).toContain("usage");
  });

  it("answers unknown paths with a 404 inside the shell instead of redirecting home", () => {
    expect(shellChildPaths).toContain("*");
  });

  it("keeps the shell on screen when a route throws", () => {
    expect(routes[0].children?.[0].errorElement).toBeTruthy();
  });
});
