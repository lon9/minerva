import { DatabasePlan } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { createMockApiClients, DB_ROUTE, database, renderDatabases, scope, target } from "./test-fixtures";

describe("DatabaseConnection", () => {
  const route = `${DB_ROUTE}/connection`;

  it("shows the connection info without any password and does not read credentials", async () => {
    const apiClients = renderDatabases(createMockApiClients(), route);

    expect(await screen.findByText("postgresql://app@db-1-rw:5432/app?sslmode=verify-full")).toBeTruthy();
    expect(screen.getByText("db-1-rw")).toBeTruthy();
    expect(screen.getByText(/only from inside the environment/i)).toBeTruthy();
    expect(apiClients.databaseAdmin.readDatabaseCredentials).not.toHaveBeenCalled();
    expect(document.body.textContent).not.toContain("s3cret-pw");
  });

  it("fetches the password only when asked to copy it, copies it, and never renders it", async () => {
    const user = userEvent.setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined);
    const apiClients = renderDatabases(createMockApiClients(), route);
    await screen.findByText("db-1-rw");

    await user.click(screen.getByRole("button", { name: "Copy password" }));

    await waitFor(() => expect(writeText).toHaveBeenCalledWith("s3cret-pw"));
    expect(apiClients.databaseAdmin.readDatabaseCredentials).toHaveBeenCalledTimes(1);
    expect(apiClients.databaseAdmin.readDatabaseCredentials).toHaveBeenCalledWith(target);
    expect(await screen.findByText("Password copied to the clipboard.")).toBeTruthy();
    expect(document.body.textContent).not.toContain("s3cret-pw");
  });

  it("copies the connection URI with the password the same way", async () => {
    const user = userEvent.setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined);
    renderDatabases(createMockApiClients(), route);
    await screen.findByText("db-1-rw");

    await user.click(screen.getByRole("button", { name: "Copy URI with password" }));

    await waitFor(() => expect(writeText).toHaveBeenCalledWith("postgresql://app:s3cret-pw@db-1-rw:5432/app"));
  });

  it("explains a failed password read", async () => {
    const user = userEvent.setup();
    renderDatabases(
      createMockApiClients({
        readDatabaseCredentials: vi.fn().mockRejectedValue(new Error("credentials are not ready yet")),
      }),
      route,
    );
    await screen.findByText("db-1-rw");

    await user.click(screen.getByRole("button", { name: "Copy password" }));

    expect(await screen.findByText(/credentials are not ready yet/)).toBeTruthy();
  });

  it("rotates the password only after confirmation and lists the config revisions to redeploy", async () => {
    const user = userEvent.setup();
    const apiClients = renderDatabases(
      createMockApiClients({
        rotateDatabaseCredentials: vi.fn().mockResolvedValue({ referencingConfigRevisions: ["cfg-7", "cfg-9"] }),
      }),
      route,
    );
    await screen.findByText("db-1-rw");

    await user.click(screen.getByRole("button", { name: "Rotate password" }));
    expect(apiClients.databaseAdmin.rotateDatabaseCredentials).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Rotate password" }));

    await waitFor(() => expect(apiClients.databaseAdmin.rotateDatabaseCredentials).toHaveBeenCalledWith(target));
    expect(await screen.findByText(/cfg-7, cfg-9/)).toBeTruthy();
  });

  it("offers a retry when the connection info fails to load", async () => {
    const getConnectionInfo = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ host: "db-1-rw", port: 5432, dbname: "app", user: "app", caCert: "", uri: "u" });
    const user = userEvent.setup();
    renderDatabases(createMockApiClients({ getConnectionInfo }), route);

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("db-1-rw")).toBeTruthy();
  });
});

describe("DatabaseBackups", () => {
  const route = `${DB_ROUTE}/backups`;

  it("lists the backups with their phase, kind and error", async () => {
    renderDatabases(createMockApiClients(), route);

    expect(await screen.findByText("b-1")).toBeTruthy();
    expect(screen.getByText("Completed")).toBeTruthy();
    expect(screen.getByText("Manual")).toBeTruthy();
    expect(screen.getByText("b-2")).toBeTruthy();
    expect(screen.getByText("Failed")).toBeTruthy();
    expect(screen.getByText("Scheduled")).toBeTruthy();
    expect(screen.getByText("s3 down")).toBeTruthy();
  });

  it("shows how far back the database can be restored", async () => {
    renderDatabases(createMockApiClients(), route);

    expect(await screen.findByText(/Earliest recovery point/)).toBeTruthy();
  });

  it("shows an empty state when there are no backups", async () => {
    renderDatabases(createMockApiClients({ listBackups: vi.fn().mockResolvedValue({ backups: [] }) }), route);

    expect(await screen.findByText("No backups yet.")).toBeTruthy();
  });

  it("starts a backup now", async () => {
    const user = userEvent.setup();
    const apiClients = renderDatabases(createMockApiClients(), route);
    await screen.findByText("b-1");

    await user.click(screen.getByRole("button", { name: "Back up now" }));

    await waitFor(() => expect(apiClients.databaseAdmin.triggerBackup).toHaveBeenCalledWith(target));
    expect(await screen.findByText("Backup started")).toBeTruthy();
  });

  it("cannot back up a stopped database", async () => {
    renderDatabases(
      createMockApiClients({ getDatabase: vi.fn().mockResolvedValue(database({ suspended: true })) }),
      route,
    );
    await screen.findByText("b-1");

    expect((screen.getByRole("button", { name: "Back up now" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("restores into a new database at a chosen time", async () => {
    const user = userEvent.setup();
    const apiClients = renderDatabases(createMockApiClients(), route);
    await screen.findByText("b-1");

    await user.type(screen.getByLabelText("New database name"), "main-restored");
    await user.type(screen.getByLabelText("Restore to (optional)"), "2026-10-05T12:00");
    await user.click(screen.getByRole("button", { name: "Restore to a new database" }));

    await waitFor(() =>
      expect(apiClients.databaseAdmin.createDatabase).toHaveBeenCalledWith({
        ...scope,
        name: "main-restored",
        plan: DatabasePlan.SMALL,
        storageGb: 20,
        highAvailability: false,
        restoreFrom: {
          databaseId: target.databaseId,
          targetTime: { seconds: BigInt(Math.floor(new Date("2026-10-05T12:00").getTime() / 1000)), nanos: 0 },
        },
      }),
    );
  });

  it("restores to the latest point when no time is given", async () => {
    const user = userEvent.setup();
    const apiClients = renderDatabases(createMockApiClients(), route);
    await screen.findByText("b-1");

    await user.type(screen.getByLabelText("New database name"), "copy");
    await user.click(screen.getByRole("button", { name: "Restore to a new database" }));

    await waitFor(() =>
      expect(apiClients.databaseAdmin.createDatabase).toHaveBeenCalledWith(
        expect.objectContaining({ restoreFrom: { databaseId: target.databaseId, targetTime: undefined } }),
      ),
    );
  });

  it("shows the API error when a restore fails", async () => {
    const user = userEvent.setup();
    renderDatabases(
      createMockApiClients({ createDatabase: vi.fn().mockRejectedValue(new Error("no such recovery point")) }),
      route,
    );
    await screen.findByText("b-1");

    await user.type(screen.getByLabelText("New database name"), "copy");
    await user.click(screen.getByRole("button", { name: "Restore to a new database" }));

    expect(await screen.findByText(/no such recovery point/)).toBeTruthy();
  });

  it("keeps Restore disabled without a name", async () => {
    renderDatabases(createMockApiClients(), route);
    await screen.findByText("b-1");

    expect((screen.getByRole("button", { name: "Restore to a new database" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
  });
});

describe("DatabaseUsage", () => {
  const route = `${DB_ROUTE}/usage`;

  it("shows the storage used against the provisioned size and the connections", async () => {
    const apiClients = renderDatabases(createMockApiClients(), route);

    expect(await screen.findByText("5.0 GiB of 20 GB")).toBeTruthy();
    expect(screen.getByText("7")).toBeTruthy();
    expect(apiClients.databaseAdmin.getUsage).toHaveBeenCalledWith(target);
  });

  it("shows no measurement instead of zero when the metrics are absent", async () => {
    renderDatabases(createMockApiClients({ getUsage: vi.fn().mockResolvedValue({ storageProvisionedGb: 20 }) }), route);

    expect(await screen.findByText("20 GB provisioned")).toBeTruthy();
    expect(screen.getAllByText("No measurement yet").length).toBe(2);
  });

  it("offers a retry when the usage cannot be read", async () => {
    renderDatabases(
      createMockApiClients({ getUsage: vi.fn().mockRejectedValue(new Error("usage is not enabled")) }),
      route,
    );

    expect(await screen.findByRole("button", { name: "Retry" })).toBeTruthy();
  });
});
