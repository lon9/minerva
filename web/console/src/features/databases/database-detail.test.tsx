import { Code, ConnectError } from "@connectrpc/connect";
import { ResourcePhase } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { createMockApiClients, DB_ID, DB_PARAM, DB_ROUTE, database, renderDatabases, target } from "./test-fixtures";

describe("DatabaseDetail", () => {
  it("loads the database named by the URL and shows its header and overview", async () => {
    const apiClients = renderDatabases(createMockApiClients(), DB_ROUTE);

    expect(await screen.findByRole("heading", { name: "main", level: 1 })).toBeTruthy();
    expect(screen.getAllByText("Ready").length).toBeGreaterThan(0);
    expect(screen.getByText("db-1-rw:5432")).toBeTruthy();
    expect(screen.getByText("Small")).toBeTruthy();
    expect(screen.getByText("20 GB")).toBeTruthy();
    expect(apiClients.databaseAdmin.getDatabase).toHaveBeenCalledWith(target);
  });

  it("links one tab per section, each with its own URL", async () => {
    renderDatabases(createMockApiClients(), DB_ROUTE);

    await screen.findByRole("heading", { name: "main" });
    const tabs = screen.getByRole("navigation", { name: "Database sections" });

    const hrefs = Array.from(tabs.querySelectorAll("a")).map((a) => [a.textContent, a.getAttribute("href")]);
    expect(hrefs).toEqual([
      ["Overview", DB_ROUTE],
      ["Backups", `${DB_ROUTE}/backups`],
      ["Connection", `${DB_ROUTE}/connection`],
      ["Usage", `${DB_ROUTE}/usage`],
      ["Settings", `${DB_ROUTE}/settings`],
    ]);
    expect(screen.getByRole("link", { name: "Overview" }).getAttribute("aria-current")).toBe("page");
  });

  it("rewrites a stale name to the canonical URL, keeping the tab", async () => {
    renderDatabases(createMockApiClients(), `${DB_ROUTE.replace(DB_PARAM, `old-name-${DB_ID}`)}/usage?x=1`);

    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`${DB_ROUTE}/usage?x=1`));
  });

  it("shows the not-found page when the database does not exist", async () => {
    renderDatabases(
      createMockApiClients({ getDatabase: vi.fn().mockRejectedValue(new ConnectError("gone", Code.NotFound)) }),
      DB_ROUTE,
    );

    expect(await screen.findByRole("heading", { name: /not found/i })).toBeTruthy();
  });

  it("shows the forbidden page when access is denied", async () => {
    renderDatabases(
      createMockApiClients({ getDatabase: vi.fn().mockRejectedValue(new ConnectError("no", Code.PermissionDenied)) }),
      DB_ROUTE,
    );

    expect(await screen.findByRole("heading", { name: /access|forbidden|permission/i })).toBeTruthy();
  });

  it("explains why a database is not ready on the overview", async () => {
    renderDatabases(
      createMockApiClients({
        getDatabase: vi.fn().mockResolvedValue(
          database({
            status: { phase: ResourcePhase.FAILED, reason: "ClusterUnrecoverable", message: "no quorum" } as never,
          }),
        ),
      }),
      DB_ROUTE,
    );

    expect(await screen.findByText("ClusterUnrecoverable: no quorum")).toBeTruthy();
  });

  it("stops a running database", async () => {
    const user = userEvent.setup();
    const apiClients = renderDatabases(createMockApiClients(), DB_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Stop" }));
    expect(apiClients.databaseAdmin.stopDatabase).not.toHaveBeenCalled();
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Stop" }));

    await waitFor(() => expect(apiClients.databaseAdmin.stopDatabase).toHaveBeenCalledWith(target));
  });

  it("does not stop the database when the confirmation is cancelled", async () => {
    const user = userEvent.setup();
    const apiClients = renderDatabases(createMockApiClients(), DB_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Stop" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Cancel" }));

    expect(apiClients.databaseAdmin.stopDatabase).not.toHaveBeenCalled();
  });

  it("starts a stopped database", async () => {
    const user = userEvent.setup();
    const apiClients = renderDatabases(
      createMockApiClients({
        getDatabase: vi
          .fn()
          .mockResolvedValue(database({ suspended: true, status: { phase: ResourcePhase.STOPPED } as never })),
      }),
      DB_ROUTE,
    );

    await user.click(await screen.findByRole("button", { name: "Start" }));

    await waitFor(() => expect(apiClients.databaseAdmin.startDatabase).toHaveBeenCalledWith(target));
  });

  it("reports a failed power change in a toast", async () => {
    const user = userEvent.setup();
    renderDatabases(
      createMockApiClients({ stopDatabase: vi.fn().mockRejectedValue(new Error("cluster busy")) }),
      DB_ROUTE,
    );

    await user.click(await screen.findByRole("button", { name: "Stop" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Stop" }));

    expect(await screen.findByText(/cluster busy/)).toBeTruthy();
  });
});
