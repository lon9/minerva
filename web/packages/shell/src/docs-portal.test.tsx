import { initializeI18n } from "@minerva/i18n";
import { ThemeProvider } from "@minerva/ui";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { DocsPortal, type DocsPortalEntry } from "./docs-portal";

initializeI18n();

const entries: DocsPortalEntry[] = [
  {
    surface: "guide",
    title: "Getting started",
    loadBody: async () => "# Getting started",
  },
  {
    surface: "mcp",
    title: "project_create_project",
    loadBody: async () => "# project_create_project",
  },
];

function Location() {
  const { pathname } = useLocation();
  return <span data-testid="location">{pathname}</span>;
}

function renderPortal(portalEntries: DocsPortalEntry[], route = "/docs") {
  return render(
    <ThemeProvider>
      <MemoryRouter initialEntries={[route]}>
        <Routes>
          <Route path="/docs/*" element={<DocsPortal entries={portalEntries} />} />
        </Routes>
        <Location />
      </MemoryRouter>
    </ThemeProvider>,
  );
}

describe("DocsPortal", () => {
  it("lists the entries as links", () => {
    renderPortal(entries);
    const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

    expect(nav.getByRole("link", { name: "Getting started" })).toBeTruthy();
    expect(nav.getByRole("link", { name: "project_create_project" })).toBeTruthy();
  });

  it("groups entries into labeled sections by surface so CLI, SDK, and API docs are distinguishable", () => {
    renderPortal([
      { surface: "guide", title: "Getting started", loadBody: async () => "" },
      { surface: "api", title: "index", loadBody: async () => "" },
      { surface: "cli", title: "minerva version", loadBody: async () => "" },
      {
        surface: "cli-operator",
        title: "minerva-operator bootstrap",
        loadBody: async () => "",
      },
      { surface: "sdk", title: "index", loadBody: async () => "" },
      {
        surface: "mcp",
        title: "project_create_project",
        loadBody: async () => "",
      },
    ]);
    const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

    for (const heading of ["Guides", "API", "CLI (minerva)", "CLI (minerva-operator)", "SDK", "MCP Tools"]) {
      expect(nav.getByRole("heading", { name: heading })).toBeTruthy();
    }
  });

  it("renders the first entry by default and marks it as the current page", async () => {
    renderPortal(entries);

    expect(
      await within(screen.getByRole("main")).findByRole("heading", {
        name: "Getting started",
      }),
    ).toBeTruthy();
    expect(screen.getByRole("link", { name: "Getting started" }).getAttribute("aria-current")).toBe("page");
  });

  it("puts the selected page in the URL when a link is followed", async () => {
    const user = userEvent.setup();
    renderPortal(entries);

    await user.click(screen.getByRole("link", { name: "project_create_project" }));

    expect(
      await within(screen.getByRole("main")).findByRole("heading", {
        name: "project_create_project",
      }),
    ).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toBe("/docs/mcp/project_create_project");
  });

  it("opens the page named in a shared URL", async () => {
    renderPortal(entries, "/docs/mcp/project_create_project");

    expect(
      await within(screen.getByRole("main")).findByRole("heading", {
        name: "project_create_project",
      }),
    ).toBeTruthy();
  });

  it("tells the reader when the page in the URL is not among the entries", () => {
    renderPortal(entries, "/docs/cli-operator/minerva-operator%20bootstrap");

    expect(within(screen.getByRole("main")).getByText("This page does not exist")).toBeTruthy();
  });

  it("links back to the console", () => {
    renderPortal(entries);

    expect(screen.getByRole("link", { name: "Back to console" }).getAttribute("href")).toBe("/");
  });

  it("says so when there is no documentation", () => {
    renderPortal([]);

    expect(within(screen.getByRole("main")).getByText("No documentation available")).toBeTruthy();
  });

  describe("long sidebar", () => {
    const cliEntries: DocsPortalEntry[] = [
      {
        surface: "guide",
        title: "Getting started",
        loadBody: async () => "# Getting started",
      },
      ...["minerva iam whoami", "minerva iam list", "minerva project create", "minerva project delete"].map(
        (title) => ({
          surface: "cli" as const,
          title,
          loadBody: async () => `# ${title}`,
        }),
      ),
      {
        surface: "cli",
        title: "minerva version",
        loadBody: async () => "# minerva version",
      },
    ];

    it("collapses CLI commands into groups by their first subcommand", () => {
      renderPortal(cliEntries);
      const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

      expect(nav.getByRole("button", { name: /^iam/ }).getAttribute("aria-expanded")).toBe("false");
      expect(nav.queryByRole("link", { name: "minerva iam whoami" })).toBeNull();
      expect(nav.getByRole("link", { name: "minerva version" })).toBeTruthy();
    });

    it("lists groups and the pages inside them alphabetically", async () => {
      const user = userEvent.setup();
      const titles = ["minerva project delete", "minerva iam whoami", "minerva project create", "minerva iam list"];
      renderPortal(
        titles.map((title) => ({
          surface: "cli" as const,
          title,
          loadBody: async () => "",
        })),
      );
      const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

      // The first entry is the current page, so its group (project) starts expanded.
      const buttons = nav.getAllByRole("button").map((b) => b.textContent ?? "");
      const [, first, second] = buttons; // [0] is the section toggle
      expect(first).toMatch(/^iam/);
      expect(second).toMatch(/^project/);

      await user.click(nav.getByRole("button", { name: /^iam/ }));
      expect(nav.getAllByRole("link").map((l) => l.textContent)).toEqual([
        "minerva iam list",
        "minerva iam whoami",
        "minerva project create",
        "minerva project delete",
      ]);
    });

    it("sorts pages outside any group alphabetically, but keeps the guides in their given order", () => {
      const cli = ["minerva version", "minerva completion", "minerva login"];
      renderPortal([
        { surface: "guide", title: "Zebra first", loadBody: async () => "" },
        { surface: "guide", title: "Alpha second", loadBody: async () => "" },
        ...cli.map((title) => ({
          surface: "cli" as const,
          title,
          loadBody: async () => "",
        })),
      ]);
      const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

      expect(nav.getAllByRole("link").map((l) => l.textContent)).toEqual([
        "Zebra first",
        "Alpha second",
        "minerva completion",
        "minerva login",
        "minerva version",
      ]);
    });

    it("lists single pages first, then the groups, each alphabetically", () => {
      const titles = [
        "minerva version",
        "minerva project delete",
        "minerva iam whoami",
        "minerva completion",
        "minerva project create",
        "minerva iam list",
      ];
      renderPortal(
        titles.map((title) => ({
          surface: "cli" as const,
          title,
          loadBody: async () => "",
        })),
      );
      const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

      const rows = nav.getAllByRole("listitem").map((li) => li.textContent ?? "");
      const expected = ["minerva completion", "minerva version", "iam", "project"];
      expect(rows).toHaveLength(expected.length);
      for (const [i, text] of expected.entries()) {
        expect(rows[i].startsWith(text)).toBe(true);
      }
    });

    it("puts a command's own page into the group of its subcommands", async () => {
      const user = userEvent.setup();
      const titles = ["minerva version", "minerva applications", "minerva applications auto-activate"];
      renderPortal(
        titles.map((title) => ({
          surface: "cli" as const,
          title,
          loadBody: async () => "",
        })),
      );
      const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

      await user.click(nav.getByRole("button", { name: /^applications/ }));

      expect(nav.getAllByRole("link").map((l) => l.textContent)).toEqual([
        "minerva version",
        "minerva applications",
        "minerva applications auto-activate",
      ]);
    });

    it("expands a group when its button is pressed", async () => {
      const user = userEvent.setup();
      renderPortal(cliEntries);
      const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

      await user.click(nav.getByRole("button", { name: /^iam/ }));

      expect(nav.getByRole("link", { name: "minerva iam whoami" })).toBeTruthy();
      expect(nav.queryByRole("link", { name: "minerva project create" })).toBeNull();
    });

    it("keeps the group of the current page expanded", () => {
      renderPortal(cliEntries, "/docs/cli/minerva%20project%20create");
      const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

      expect(nav.getByRole("link", { name: "minerva project create" }).getAttribute("aria-current")).toBe("page");
    });

    it("collapses the group of the current page when its button is pressed", async () => {
      const user = userEvent.setup();
      renderPortal(cliEntries, "/docs/cli/minerva%20project%20create");
      const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

      await user.click(nav.getByRole("button", { name: /^project/ }));

      expect(nav.queryByRole("link", { name: "minerva project create" })).toBeNull();
    });

    it("collapses and expands a whole section", async () => {
      const user = userEvent.setup();
      renderPortal(cliEntries);
      const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

      await user.click(nav.getByRole("button", { name: /^Guides/ }));

      expect(nav.queryByRole("link", { name: "Getting started" })).toBeNull();
    });

    it("filters pages by title and expands the matching groups", async () => {
      const user = userEvent.setup();
      renderPortal(cliEntries);
      const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

      await user.type(nav.getByRole("searchbox", { name: "Filter pages" }), "WHOAMI");

      expect(nav.getByRole("link", { name: "minerva iam whoami" })).toBeTruthy();
      expect(nav.queryByRole("link", { name: "minerva iam list" })).toBeNull();
      expect(nav.queryByRole("link", { name: "Getting started" })).toBeNull();
    });

    it("says so when the filter matches nothing", async () => {
      const user = userEvent.setup();
      renderPortal(cliEntries);
      const nav = within(screen.getByRole("navigation", { name: "Documentation" }));

      await user.type(nav.getByRole("searchbox", { name: "Filter pages" }), "zzz");

      expect(nav.getByText("No matching pages")).toBeTruthy();
    });
  });
});
