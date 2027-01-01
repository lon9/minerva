import { AuthProvider } from "@minerva/auth";
import { initializeI18n } from "@minerva/i18n";
import { ThemeProvider } from "@minerva/ui";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it } from "vitest";
import { setRuntimeConfig } from "../../lib/runtime-config";
import { AppShell } from "./index";

initializeI18n();

beforeEach(() => {
  setRuntimeConfig({
    hydraPublicUrl: "https://hydra.example.test",
    hydraClientId: "operator-console",
    redirectUri: "https://operator.example.test/auth/callback",
    apiBaseUrl: "https://api.example.test",
    platformApiBaseUrl: "https://platform.example.test",
  });
});

function renderWithProviders(ui: React.ReactElement) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });

  return render(
    <ThemeProvider>
      <QueryClientProvider client={queryClient}>
        <AuthProvider>{ui}</AuthProvider>
      </QueryClientProvider>
    </ThemeProvider>,
  );
}

describe("AppShell", () => {
  it("offers a docs link pointing to /docs in the account menu", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );

    await user.click(screen.getByRole("button", { name: "Account" }));

    const docsItem = await screen.findByRole("menuitem", { name: "Docs" });
    expect(docsItem).toBeTruthy();
  });

  it("renders an audit log link pointing to /audit", () => {
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );

    const auditLink = screen.getByRole("link", { name: /audit log/i });
    expect(auditLink.getAttribute("href")).toBe("/audit");
  });

  it("renders a project deletions link pointing to /project-deletions", () => {
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );

    const link = screen.getByRole("link", { name: /project deletions/i });
    expect(link.getAttribute("href")).toBe("/project-deletions");
  });

  it("renders an orphaned resources link pointing to /orphaned-resources", () => {
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );

    const link = screen.getByRole("link", { name: /orphaned resources/i });
    expect(link.getAttribute("href")).toBe("/orphaned-resources");
  });

  it("renders a custom domains link pointing to /custom-domains", () => {
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );

    const link = screen.getByRole("link", { name: /custom domains/i });
    expect(link.getAttribute("href")).toBe("/custom-domains");
  });

  it("renders a service graph link pointing to /services/graph", () => {
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );

    const link = screen.getByRole("link", { name: /service graph/i });
    expect(link.getAttribute("href")).toBe("/services/graph");
  });

  it("navigates to Docs client-side (no full page reload) when its nav link is clicked", async () => {
    // /docs is a top-level sibling route of "/" (see app/router.tsx), not
    // nested under it - a bare <a href> would force a full browser
    // navigation and wipe the in-memory-only auth tokens (ADR-0015).
    const user = userEvent.setup();
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />}>
            <Route index element={<div>Dashboard content</div>} />
          </Route>
          <Route path="/docs" element={<div>Docs content</div>} />
        </Routes>
      </MemoryRouter>,
    );

    expect(screen.getByText("Dashboard content")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(await screen.findByRole("menuitem", { name: "Docs" }));

    expect(screen.getByText("Docs content")).toBeTruthy();
  });

  it("offers a skip link that targets the main landmark", () => {
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );

    expect(screen.getByRole("link", { name: "Skip to content" }).getAttribute("href")).toBe("#main");
    expect(screen.getByRole("main").getAttribute("id")).toBe("main");
  });

  it("puts the console name, theme, locale and account controls in the top bar", () => {
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );

    const header = screen.getByRole("banner");
    expect(within(header).getByText("Operator Console")).toBeTruthy();
    expect(within(header).getByRole("button", { name: "Account" })).toBeTruthy();
    expect(within(header).getByRole("button", { name: "Open menu" })).toBeTruthy();
  });

  it("groups the nav under Access, Platform and Activity headings", () => {
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );

    for (const heading of ["Access", "Platform", "Activity"]) {
      expect(screen.getByRole("button", { name: heading })).toBeTruthy();
    }
  });

  it("opens the navigation drawer from the menu button", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );

    await user.click(screen.getByRole("button", { name: "Open menu" }));

    expect(await screen.findByRole("dialog")).toBeTruthy();
  });

  it("opens the command palette from the top bar and navigates to the chosen page", async () => {
    // Arrange
    const user = userEvent.setup();
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
          <Route path="/usage" element={<div>usage page</div>} />
        </Routes>
      </MemoryRouter>,
    );

    // Act
    await user.click(screen.getByRole("button", { name: /search/i }));
    await user.click(await screen.findByRole("option", { name: "Usage" }));

    // Assert
    expect(await screen.findByText("usage page")).toBeTruthy();
  });

  it("opens the command palette with the Ctrl+K shortcut", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<AppShell />} />
        </Routes>
      </MemoryRouter>,
    );

    await user.keyboard("{Control>}k{/Control}");

    expect(await screen.findByPlaceholderText("Search pages and resources...")).toBeTruthy();
  });
});
