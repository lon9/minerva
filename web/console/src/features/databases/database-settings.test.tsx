import { DatabasePlan } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import {
  createMockApiClients,
  DATABASES_ROUTE,
  DB_ID,
  DB_ROUTE,
  database,
  renderDatabases,
  scope,
  target,
} from "./test-fixtures";

function renderSettings(value = database(), overrides: Record<string, unknown> = {}) {
  return renderDatabases(
    createMockApiClients({ getDatabase: vi.fn().mockResolvedValue(value), ...overrides }),
    `${DB_ROUTE}/settings`,
  );
}

async function setStorage(user: ReturnType<typeof userEvent.setup>, value: string) {
  const input = await screen.findByLabelText(/^Storage/);
  await user.clear(input);
  await user.type(input, value);
}

const saveButton = () => screen.getByRole("button", { name: "Save settings" }) as HTMLButtonElement;

describe("DatabaseSettings", () => {
  it("prefills the form with the current settings", async () => {
    renderSettings(database({ displayName: "main", storageGb: 20, highAvailability: true }));

    expect(((await screen.findByLabelText("Display name")) as HTMLInputElement).value).toBe("main");
    expect((screen.getByLabelText(/^Storage/) as HTMLInputElement).value).toBe("20");
    expect(screen.getByRole("combobox", { name: "Plan" }).textContent).toContain("Small");
    expect(screen.getByRole("combobox", { name: "PostgreSQL version" }).textContent).toContain("17");
    expect((screen.getByLabelText("High availability") as HTMLInputElement).checked).toBe(true);
  });

  it("saves only the changed fields in the update mask", async () => {
    const user = userEvent.setup();
    const apiClients = renderSettings(database({ deletionProtection: true }));

    await setStorage(user, "50");
    await user.click(screen.getByLabelText("Deletion protection"));
    await user.click(saveButton());

    await waitFor(() =>
      expect(apiClients.databaseAdmin.updateDatabase).toHaveBeenCalledWith({
        ...target,
        resource: { storageGb: 50, deletionProtection: false, etag: "etag-1" },
        updateMask: { paths: ["storage_gb", "deletion_protection"] },
      }),
    );
    expect(await screen.findByText("Settings updated")).toBeTruthy();
  });

  it("enables pgvector, and locks the box once it is on", async () => {
    const user = userEvent.setup();
    const apiClients = renderSettings();

    await user.click(await screen.findByLabelText(/pgvector/));
    await user.click(saveButton());

    await waitFor(() =>
      expect(apiClients.databaseAdmin.updateDatabase).toHaveBeenCalledWith({
        ...target,
        resource: { extensions: ["vector"], etag: "etag-1" },
        updateMask: { paths: ["extensions"] },
      }),
    );
  });

  it("does not offer to turn pgvector off", async () => {
    renderSettings(database({ extensions: ["vector"] }));

    const box = (await screen.findByLabelText(/pgvector/)) as HTMLInputElement;

    expect(box.checked).toBe(true);
    expect(box.disabled).toBe(true);
  });

  it("keeps Save disabled while nothing changed", async () => {
    renderSettings();

    await screen.findByLabelText("Display name");

    expect(saveButton().disabled).toBe(true);
  });

  it("refuses a storage size below the current one, because volumes cannot shrink", async () => {
    const user = userEvent.setup();
    renderSettings(database({ storageGb: 20 }));

    await setStorage(user, "10");

    expect(screen.getByText("Storage can only grow.")).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
  });

  it("offers only the same or a newer PostgreSQL version, and warns about a major upgrade", async () => {
    const user = userEvent.setup();
    renderSettings(database({ version: "17" }));

    await user.click(await screen.findByRole("combobox", { name: "PostgreSQL version" }));
    const options = screen.getAllByRole("option").map((o) => o.textContent);
    expect(options).toEqual(["17", "18", "19"]);
    await user.click(screen.getByRole("option", { name: "18" }));

    expect(screen.getByText(/successful backup/i)).toBeTruthy();
  });

  it("changes the plan", async () => {
    const user = userEvent.setup();
    const apiClients = renderSettings();

    await user.click(await screen.findByRole("combobox", { name: "Plan" }));
    await user.click(await screen.findByRole("option", { name: "Medium (up to 500 GB)" }));
    await user.click(saveButton());

    await waitFor(() =>
      expect(apiClients.databaseAdmin.updateDatabase).toHaveBeenCalledWith(
        expect.objectContaining({
          resource: { plan: DatabasePlan.MEDIUM, etag: "etag-1" },
          updateMask: { paths: ["plan"] },
        }),
      ),
    );
  });

  it("shows the API error in a toast when saving fails", async () => {
    const user = userEvent.setup();
    renderSettings(database(), { updateDatabase: vi.fn().mockRejectedValue(new Error("plan change blocked")) });

    await setStorage(user, "30");
    await user.click(saveButton());

    expect(await screen.findByText(/plan change blocked/)).toBeTruthy();
  });

  describe("delete", () => {
    it("deletes only after the database id is typed, then returns to the list", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings();

      await user.click(await screen.findByRole("button", { name: "Delete database" }));
      const dialog = await screen.findByRole("alertdialog");
      const confirm = within(dialog).getByRole("button", { name: "Delete database" }) as HTMLButtonElement;
      expect(confirm.disabled).toBe(true);
      await user.type(within(dialog).getByLabelText(`Type the database name (main) to confirm`), "main");
      await user.click(confirm);

      await waitFor(() => expect(apiClients.databaseAdmin.deleteDatabase).toHaveBeenCalledWith(target));
      await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(DATABASES_ROUTE));
    });

    it("does not offer to delete while deletion protection is on", async () => {
      renderSettings(database({ deletionProtection: true }));

      const button = (await screen.findByRole("button", { name: "Delete database" })) as HTMLButtonElement;

      expect(button.disabled).toBe(true);
      expect(screen.getByText(/Deletion protection is on/)).toBeTruthy();
    });

    it("reports the config revisions that still reference a deleted database", async () => {
      const user = userEvent.setup();
      renderSettings(database(), {
        deleteDatabase: vi.fn().mockResolvedValue({ referencingConfigRevisions: ["cfg-7"] }),
      });

      await user.click(await screen.findByRole("button", { name: "Delete database" }));
      const dialog = await screen.findByRole("alertdialog");
      await user.type(within(dialog).getByLabelText(/Type the database name/), "main");
      await user.click(within(dialog).getByRole("button", { name: "Delete database" }));

      expect(await screen.findByText(/cfg-7/)).toBeTruthy();
    });
  });

  it("keeps the scope on the requests", async () => {
    const apiClients = renderSettings();
    await screen.findByLabelText("Display name");

    expect(apiClients.databaseAdmin.getDatabase).toHaveBeenCalledWith({ ...scope, databaseId: DB_ID });
  });
});
