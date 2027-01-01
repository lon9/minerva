import { initializeI18n } from "@minerva/i18n";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { NavGroup } from "./nav-types";
import { SideNav } from "./side-nav";

initializeI18n();

const APPS = "/o/acme-o1/p/web-p1/e/prod-e1/applications";

function buildGroups(): NavGroup[] {
  return [
    {
      id: "overview",
      labelKey: "nav.group.overview",
      items: [{ id: "dashboard", labelKey: "nav.dashboard", to: "/o/acme-o1/p/web-p1", end: true }],
    },
    {
      id: "compute",
      labelKey: "nav.group.compute",
      items: [
        { id: "applications", labelKey: "nav.applications", to: APPS },
        { id: "functions", labelKey: "nav.functions", to: "/o/acme-o1/p/web-p1/e/prod-e1/functions" },
      ],
    },
    {
      id: "data",
      labelKey: "nav.group.data",
      items: [{ id: "storage", labelKey: "nav.storage", to: "/o/acme-o1/p/web-p1/storage" }],
    },
  ];
}

function renderNav(opts: { path?: string; onNavigate?: () => void } = {}) {
  const groups = buildGroups();
  return render(
    <MemoryRouter initialEntries={[opts.path ?? APPS]}>
      <SideNav groups={groups} onNavigate={opts.onNavigate} />
    </MemoryRouter>,
  );
}

describe("SideNav", () => {
  beforeEach(() => window.localStorage.clear());

  it("is a labelled navigation landmark with a heading per group", () => {
    renderNav();

    const nav = screen.getByRole("navigation", { name: "Main" });
    for (const heading of ["Overview", "Compute", "Data"]) {
      expect(within(nav).getByRole("button", { name: new RegExp(heading) })).toBeTruthy();
    }
  });

  it("links items to their scoped URLs", () => {
    renderNav();

    expect(screen.getByRole("link", { name: "Applications" }).getAttribute("href")).toBe(APPS);
    expect(screen.getByRole("link", { name: "Storage" }).getAttribute("href")).toBe("/o/acme-o1/p/web-p1/storage");
  });

  it("marks only the current page", () => {
    renderNav();

    expect(screen.getByRole("link", { name: "Applications" }).getAttribute("aria-current")).toBe("page");
    expect(screen.getByRole("link", { name: "Functions" }).getAttribute("aria-current")).toBeNull();
  });

  it("does not keep the dashboard highlighted on sub-pages", () => {
    renderNav();

    expect(screen.getByRole("link", { name: "Dashboard" }).getAttribute("aria-current")).toBeNull();
  });

  it("collapses and expands a group from its heading", async () => {
    const user = userEvent.setup();
    renderNav();
    const toggle = screen.getByRole("button", { name: /Data/ });
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    await user.click(toggle);

    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByRole("link", { name: "Storage" })).toBeNull();

    await user.click(toggle);

    expect(screen.getByRole("link", { name: "Storage" })).toBeTruthy();
  });

  it("remembers collapsed groups across mounts", async () => {
    const user = userEvent.setup();
    const first = renderNav();
    await user.click(screen.getByRole("button", { name: /Data/ }));
    first.unmount();

    renderNav();

    expect(screen.getByRole("button", { name: /Data/ }).getAttribute("aria-expanded")).toBe("false");
  });

  it("keeps the group of the current page open even if it was collapsed", async () => {
    window.localStorage.setItem("minerva.navCollapsed", JSON.stringify(["compute"]));

    renderNav();

    expect(screen.getByRole("link", { name: "Applications" })).toBeTruthy();
  });

  it("collapses the group of the current page from its heading", async () => {
    const user = userEvent.setup();
    renderNav();
    const toggle = screen.getByRole("button", { name: /Compute/ });

    await user.click(toggle);

    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByRole("link", { name: "Applications" })).toBeNull();
  });

  it("reports navigation so a drawer can close", async () => {
    const user = userEvent.setup();
    const onNavigate = vi.fn();
    renderNav({ onNavigate });

    await user.click(screen.getByRole("link", { name: "Functions" }));

    expect(onNavigate).toHaveBeenCalledTimes(1);
  });
});
