import { DatabasePlan, ResourcePhase } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import {
  createMockApiClients,
  DATABASES_ROUTE,
  DB_ID,
  DB_PARAM,
  database,
  ENV_ID,
  PROJECT_ID,
  renderDatabases,
} from "./test-fixtures";

const OTHER_ID = "99999999-9999-4999-8999-999999999999";

function withList(databases: unknown[]) {
  return createMockApiClients({ listDatabases: vi.fn().mockResolvedValue({ databases, nextPageToken: "" }) });
}

describe("DatabaseList", () => {
  it("shows how much of the Project's Database limits is used", async () => {
    renderDatabases(withList([database()]));

    expect(await screen.findByText("Databases 2 / 10, storage 40 / 500 GB (whole project)")).toBeTruthy();
  });

  it("shows when each database was created", async () => {
    renderDatabases(withList([database({ createTime: { seconds: 1_700_000_000n, nanos: 0 } })]));

    await screen.findByText("main");
    const table = within(screen.getByRole("table"));
    expect(table.getByRole("columnheader", { name: /Created/ })).toBeTruthy();
    expect(table.getByText((_, el) => el?.tagName === "TIME")).toBeTruthy();
  });

  it("lists the Environment's databases with plan, storage, version, endpoint and status", async () => {
    const apiClients = renderDatabases(
      withList([
        database(),
        database({
          databaseId: OTHER_ID,
          displayName: "analytics",
          plan: DatabasePlan.MEDIUM,
          storageGb: 200,
          highAvailability: true,
        }),
      ]),
    );

    expect(await screen.findByText("main")).toBeTruthy();
    expect(screen.getByText("analytics")).toBeTruthy();
    expect(screen.getByText("Small")).toBeTruthy();
    expect(screen.getByText("Medium")).toBeTruthy();
    expect(screen.getByText("200 GB")).toBeTruthy();
    expect(screen.getAllByText("db-1-rw:5432").length).toBe(2);
    expect(within(screen.getByRole("table")).getAllByText("Ready").length).toBe(2);
    expect(screen.getByText("HA")).toBeTruthy();
    expect(apiClients.databaseAdmin.listDatabases).toHaveBeenCalledWith({
      projectId: PROJECT_ID,
      environmentId: ENV_ID,
    });
  });

  it("offers a copy button for each endpoint and keeps the long value on one line", async () => {
    renderDatabases(withList([database()]));

    await screen.findByText("main");
    const table = within(screen.getByRole("table"));
    const endpoint = table.getByText("db-1-rw:5432");
    expect(endpoint.className).toContain("truncate");
    expect(endpoint.getAttribute("title")).toBe("db-1-rw:5432");
    expect(table.getByRole("button", { name: /Copy/ })).toBeTruthy();
  });

  it("puts the Status column right after Name so it stays visible when the table scrolls sideways", async () => {
    renderDatabases(createMockApiClients());

    await screen.findByText("main");
    const headers = within(screen.getByRole("table")).getAllByRole("columnheader");
    expect(headers[0]?.textContent).toContain("Name");
    expect(headers[1]?.textContent).toBe("Status");
  });

  it("links each database to its detail page, named for readability", async () => {
    renderDatabases(createMockApiClients());

    const link = await screen.findByRole("link", { name: "main" });

    expect(link.getAttribute("href")).toBe(`${DATABASES_ROUTE}/${DB_PARAM}`);
  });

  it("marks a database with deletion protection", async () => {
    renderDatabases(withList([database({ deletionProtection: true })]));

    expect(await screen.findByText("Protected")).toBeTruthy();
  });

  it("shows why a database is not ready", async () => {
    renderDatabases(
      withList([
        database({
          status: { phase: ResourcePhase.FAILED, reason: "ClusterUnrecoverable", message: "no quorum" } as never,
        }),
      ]),
    );

    const reason = await screen.findByText("ClusterUnrecoverable: no quorum");
    expect(reason.className).toContain("text-destructive");
    expect(within(screen.getByRole("table")).getByText("Failed")).toBeTruthy();
  });

  it("narrows the list with the status filter", async () => {
    const user = userEvent.setup();
    renderDatabases(
      withList([
        database(),
        database({
          databaseId: OTHER_ID,
          displayName: "broken",
          status: { phase: ResourcePhase.FAILED, reason: "", message: "" } as never,
        }),
      ]),
    );

    expect(await screen.findByText("2 of 2")).toBeTruthy();
    await user.selectOptions(screen.getByRole("combobox", { name: "Status" }), "failed");

    expect(screen.getByText("broken")).toBeTruthy();
    expect(screen.queryByText("main")).toBeNull();
    expect(screen.getByText("1 of 2")).toBeTruthy();
  });

  it("shows an empty state when there are no databases", async () => {
    renderDatabases(withList([]));

    expect(await screen.findByText("No databases yet")).toBeTruthy();
  });

  it("offers a retry when the list fails to load", async () => {
    const listDatabases = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ databases: [database()] });
    const user = userEvent.setup();
    renderDatabases(createMockApiClients({ listDatabases }));

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("main")).toBeTruthy();
  });

  it("filters the table by the ?q= query param", async () => {
    const user = userEvent.setup();
    renderDatabases(withList([database(), database({ databaseId: OTHER_ID, displayName: "analytics" })]));

    await user.type(await screen.findByRole("searchbox", { name: "Filter databases" }), "analy");

    expect(screen.queryByText("main")).toBeNull();
    expect(screen.getByText("analytics")).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toContain("q=analy");
  });

  describe("create", () => {
    async function openDialog(user: ReturnType<typeof userEvent.setup>) {
      await user.click(await screen.findByRole("button", { name: "Create database" }));
      return screen.findByRole("dialog");
    }

    async function fill(user: ReturnType<typeof userEvent.setup>, storage = "5") {
      const dialog = await openDialog(user);
      await user.type(within(dialog).getByLabelText("Display name"), "orders");
      await user.type(within(dialog).getByLabelText("Name"), "orders-db");
      await user.type(within(dialog).getByLabelText(/^Storage/), storage);
      return dialog;
    }

    it("creates a database with the Nano plan, version 17 and protection on by default, then opens it", async () => {
      const user = userEvent.setup();
      const apiClients = renderDatabases(createMockApiClients());
      await screen.findByText("main");

      const dialog = await fill(user);
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      await waitFor(() =>
        expect(apiClients.databaseAdmin.createDatabase).toHaveBeenCalledWith({
          projectId: PROJECT_ID,
          environmentId: ENV_ID,
          name: "orders-db",
          displayName: "orders",
          plan: DatabasePlan.NANO,
          storageGb: 5,
          version: "17",
          highAvailability: false,
          deletionProtection: true,
          extensions: [],
        }),
      );
      await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`${DATABASES_ROUTE}/main-${DB_ID}`));
    });

    it("sends the chosen plan, version and options", async () => {
      const user = userEvent.setup();
      const apiClients = renderDatabases(createMockApiClients());
      await screen.findByText("main");

      const dialog = await fill(user, "120");
      await user.click(within(dialog).getByRole("combobox", { name: "Plan" }));
      await user.click(await screen.findByRole("option", { name: "Medium (up to 500 GB)" }));
      await user.click(within(dialog).getByRole("combobox", { name: "PostgreSQL version" }));
      await user.click(await screen.findByRole("option", { name: "16" }));
      await user.click(within(dialog).getByLabelText("High availability"));
      await user.click(within(dialog).getByLabelText("Deletion protection"));
      await user.click(within(dialog).getByLabelText(/pgvector/));
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      await waitFor(() =>
        expect(apiClients.databaseAdmin.createDatabase).toHaveBeenCalledWith({
          projectId: PROJECT_ID,
          environmentId: ENV_ID,
          name: "orders-db",
          displayName: "orders",
          plan: DatabasePlan.MEDIUM,
          storageGb: 120,
          version: "16",
          highAvailability: true,
          deletionProtection: false,
          extensions: ["vector"],
        }),
      );
    });

    it("keeps Create disabled until a name and a storage size within the plan's cap are given", async () => {
      const user = userEvent.setup();
      renderDatabases(createMockApiClients());
      const dialog = await openDialog(user);
      const create = within(dialog).getByRole("button", { name: "Create" }) as HTMLButtonElement;

      expect(create.disabled).toBe(true);
      await user.type(within(dialog).getByLabelText("Display name"), "orders");
      await user.type(within(dialog).getByLabelText("Name"), "orders-db");
      await user.type(within(dialog).getByLabelText(/^Storage/), "11");
      expect(create.disabled).toBe(true);
      expect(within(dialog).getByText("This plan allows at most 10 GB.")).toBeTruthy();
      await user.clear(within(dialog).getByLabelText(/^Storage/));
      await user.type(within(dialog).getByLabelText(/^Storage/), "10");
      expect(create.disabled).toBe(false);
    });

    it("shows the API error in the dialog when creating fails", async () => {
      const user = userEvent.setup();
      renderDatabases(createMockApiClients({ createDatabase: vi.fn().mockRejectedValue(new Error("quota exceeded")) }));
      await screen.findByText("main");

      const dialog = await fill(user);
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      expect(await within(dialog).findByText(/quota exceeded/)).toBeTruthy();
    });
  });
});
