import { AuthProvider } from "@minerva/auth";
import { initializeI18n } from "@minerva/i18n";
import { ThemeProvider } from "@minerva/ui";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { setRuntimeConfig } from "../../lib/runtime-config";
import { AppShell } from "./index";

initializeI18n();

const O1 = "11111111-1111-4111-8111-111111111111";
const P1 = "22222222-2222-4222-8222-222222222222";
const E1 = "33333333-3333-4333-8333-333333333333";
const ENV_URL = `/o/acme-${O1}/p/web-${P1}/e/prod-${E1}/applications`;

beforeEach(() => {
  window.localStorage.clear();
  setRuntimeConfig({
    hydraPublicUrl: "https://hydra.example.test",
    hydraClientId: "web-console",
    redirectUri: "https://console.example.test/auth/callback",
    apiBaseUrl: "https://api.example.test",
  });
  // The shell's own queries (bell, user menu, switchers) have no server here.
  vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new Error("offline")));
});

function renderShellAt(path: string) {
  const router = createMemoryRouter(
    [
      {
        path: "/",
        element: <AppShell />,
        children: [
          { path: "o", element: <p>organization picker</p> },
          { path: "o/:org/*", element: <p>page content</p> },
          { path: "o/:org/p/:project/*", element: <p>page content</p> },
          { path: "o/:org/p/:project/e/:env/*", element: <p>page content</p> },
          { path: "docs", element: <p>docs page</p> },
        ],
      },
    ],
    { initialEntries: [path] },
  );
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <ThemeProvider>
      <QueryClientProvider client={queryClient}>
        <AuthProvider>
          <RouterProvider router={router} />
        </AuthProvider>
      </QueryClientProvider>
    </ThemeProvider>,
  );
  return router;
}

describe("AppShell layout", () => {
  it("offers a skip link to the main content", () => {
    renderShellAt(ENV_URL);

    expect(screen.getByRole("link", { name: "Skip to content" }).getAttribute("href")).toBe("#main");
    expect(screen.getByRole("main").id).toBe("main");
  });

  it("renders the routed page inside the main landmark", () => {
    renderShellAt(ENV_URL);

    expect(within(screen.getByRole("main")).getByText("page content")).toBeTruthy();
  });

  it("puts the scope breadcrumb, theme and language switchers and account menu in the top bar", () => {
    renderShellAt(ENV_URL);

    const header = screen.getByRole("banner");
    expect(within(header).getByRole("navigation", { name: "Current scope" })).toBeTruthy();
    expect(within(header).getByRole("combobox", { name: "Theme" })).toBeTruthy();
    expect(within(header).getByRole("combobox", { name: "Language" })).toBeTruthy();
    expect(within(header).getByRole("button", { name: "Account" })).toBeTruthy();
  });

  it("links the product name to /", () => {
    renderShellAt(ENV_URL);

    expect(within(screen.getByRole("banner")).getByRole("link", { name: "minerva" }).getAttribute("href")).toBe("/");
  });
});

describe("AppShell navigation", () => {
  it("shows the project's grouped navigation inside a project", () => {
    renderShellAt(ENV_URL);

    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(
      within(nav)
        .getByRole("link", { name: /^Applications/ })
        .getAttribute("href"),
    ).toBe(ENV_URL);
    expect(within(nav).getByRole("button", { name: /Compute/ })).toBeTruthy();
    expect(within(nav).getByRole("link", { name: "Storage" }).getAttribute("href")).toBe(
      `/o/acme-${O1}/p/web-${P1}/storage`,
    );
  });

  it("shows only organization pages at organization level", () => {
    renderShellAt(`/o/acme-${O1}/members`);

    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "Projects" })).toBeTruthy();
    expect(within(nav).getByRole("link", { name: "Members" })).toBeTruthy();
    expect(within(nav).queryByRole("link", { name: /^Applications/ })).toBeNull();
  });

  it("shows no navigation before an organization is chosen", () => {
    renderShellAt("/o");

    expect(screen.queryByRole("navigation", { name: "Main" })).toBeNull();
    expect(screen.getByText("organization picker")).toBeTruthy();
  });

  it("opens the navigation in a drawer on narrow screens and closes it after following a link", async () => {
    const user = userEvent.setup();
    const router = renderShellAt(ENV_URL);

    await user.click(screen.getByRole("button", { name: "Open menu" }));
    const drawer = await screen.findByRole("dialog", { name: "Main" });
    await user.click(within(drawer).getByRole("link", { name: "Storage" }));

    expect(router.state.location.pathname).toBe(`/o/acme-${O1}/p/web-${P1}/storage`);
    expect(screen.queryByRole("dialog", { name: "Main" })).toBeNull();
  });
});

describe("AppShell command palette", () => {
  it("opens on Cmd+K and jumps to a page", async () => {
    const user = userEvent.setup();
    const router = renderShellAt(ENV_URL);

    await user.keyboard("{Meta>}k{/Meta}");
    const palette = await screen.findByRole("dialog", { name: "Command palette" });
    await user.click(within(palette).getByText("Audit Log"));

    expect(router.state.location.pathname).toBe(`/o/acme-${O1}/p/web-${P1}/audit`);
  });

  it("opens from the top bar button", async () => {
    const user = userEvent.setup();
    renderShellAt(ENV_URL);

    await user.click(screen.getByRole("button", { name: /^Search/ }));

    expect(await screen.findByRole("dialog", { name: "Command palette" })).toBeTruthy();
  });
});
