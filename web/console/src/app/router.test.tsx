import { useAuth } from "@minerva/auth";
import { listDocs } from "@minerva/docs-content";
import { ThemeProvider } from "@minerva/ui";
import { render, screen, waitFor } from "@testing-library/react";
import { createMemoryRouter, matchRoutes, RouterProvider } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { routes } from "./router";

vi.mock("@minerva/auth", () => ({
  useAuth: vi.fn(),
  // The guard itself is covered in packages/auth; these tests only assert
  // which routes sit outside it and which inside.
  RequireAuth: ({ children }: { children: unknown }) => children,
}));

vi.mock("@minerva/docs-content", () => ({
  listDocs: vi.fn(() => []),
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

describe("router: /__catalog (dev only)", () => {
  it("renders the UI catalog without authentication in development builds", async () => {
    const router = createMemoryRouter(routes, { initialEntries: ["/__catalog"] });

    render(
      <ThemeProvider>
        <RouterProvider router={router} />
      </ThemeProvider>,
    );

    await waitFor(() => expect(screen.getByRole("heading", { level: 1, name: "UI catalog" })).toBeTruthy());
  });
});

describe("router: scoped URLs (ADR-0124)", () => {
  const leaf = (path: string) => matchRoutes(routes, path)?.at(-1);

  it.each([
    ["/o", "o"],
    ["/o/acme-1", "(index)"],
    ["/o/acme-1/members", "members"],
    ["/o/acme-1/p/web-2", "(index)"],
    ["/o/acme-1/p/web-2/environments", "environments"],
    ["/o/acme-1/p/web-2/services", "services"],
    ["/o/acme-1/p/web-2/storage", "storage/*"],
    ["/o/acme-1/p/web-2/storage/photos", "storage/*"],
    ["/o/acme-1/p/web-2/storage/photos/2026/summer", "storage/*"],
    ["/o/acme-1/p/web-2/registry", "registry/*"],
    ["/o/acme-1/p/web-2/registry/team/web", "registry/*"],
    ["/o/acme-1/p/web-2/pubsub", "pubsub/*"],
    ["/o/acme-1/p/web-2/pubsub/subscriptions", "pubsub/*"],
    ["/o/acme-1/p/web-2/iam/roles", "iam/*"],
    ["/o/acme-1/p/web-2/audit", "audit"],
    ["/o/acme-1/p/web-2/usage", "usage"],
    ["/o/acme-1/p/web-2/notifications", "notifications"],
    ["/o/acme-1/p/web-2/e/prod-3", "(index)"],
    ["/o/acme-1/p/web-2/e/prod-3/applications", "applications/*"],
    ["/o/acme-1/p/web-2/e/prod-3/functions", "functions/*"],
    ["/o/acme-1/p/web-2/e/prod-3/databases", "databases/*"],
    ["/o/acme-1/p/web-2/e/prod-3/databases/main-4/backups", "databases/*"],
    ["/o/acme-1/p/web-2/e/prod-3/builds", "builds"],
    ["/o/acme-1/p/web-2/e/prod-3/releases", "releases"],
    ["/o/acme-1/p/web-2/e/prod-3/configs", "configs"],
    ["/o/acme-1/p/web-2/e/prod-3/git-credentials", "git-credentials"],
    ["/o/acme-1/p/web-2/ai", "ai"],
    ["/github-app/callback", "github-app/callback"],
  ])("resolves %s", (path, routePath) => {
    const match = leaf(path);

    expect(match?.route.path ?? "(index)").toBe(routePath);
  });

  it("puts every scoped page under the shell", () => {
    const chain = matchRoutes(routes, "/o/acme-1/p/web-2/e/prod-3/applications")?.map((m) => m.route.path);

    expect(chain).toEqual(["/", "o/:org", "p/:project", "e/:env", "applications/*"]);
  });

  it("extracts the scope params", () => {
    const params = matchRoutes(routes, "/o/acme-1/p/web-2/e/prod-3/applications")?.at(-1)?.params;

    expect(params).toMatchObject({ org: "acme-1", project: "web-2", env: "prod-3" });
  });

  it("does not keep the old flat URLs", () => {
    for (const path of ["/applications", "/projects", "/organizations", "/buckets", "/iam/roles", "/environments"]) {
      expect(leaf(path)?.route.path, path).toBe("*");
    }
  });
});
