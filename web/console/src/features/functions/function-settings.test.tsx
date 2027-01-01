import { FunctionAuth } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import {
  createMockApiClients,
  ENV_ID,
  FN_ID,
  FN_ROUTE,
  FUNCTIONS_ROUTE,
  fn,
  fnWithSettings,
  PROJECT_ID,
  renderFunctions,
  TRIGGER_PUBSUB,
} from "./test-fixtures";

const target = { projectId: PROJECT_ID, environmentId: ENV_ID, functionId: FN_ID };

function renderSettings(overrides: Record<string, Record<string, unknown>> = {}, fnValue: unknown = fn()) {
  return renderFunctions(
    createMockApiClients({
      ...overrides,
      functionAdmin: { getFunction: vi.fn().mockResolvedValue(fnValue), ...overrides.functionAdmin },
    }),
    `${FN_ROUTE}/settings`,
  );
}

async function setNumber(user: ReturnType<typeof userEvent.setup>, label: string | RegExp, value: string) {
  const input = await screen.findByLabelText(label);
  await user.clear(input);
  await user.type(input, value);
}

describe("FunctionSettings", () => {
  describe("general settings", () => {
    it("prefills the form with the current settings", async () => {
      renderSettings(
        {},
        fnWithSettings({ concurrency: 3, timeoutSeconds: 45, scaling: { minInstances: 1, maxInstances: 8 } }),
      );

      expect(((await screen.findByLabelText("Display name")) as HTMLInputElement).value).toBe("Hello");
      expect((screen.getByLabelText("Concurrency") as HTMLInputElement).value).toBe("3");
      expect((screen.getByLabelText("Timeout (seconds)") as HTMLInputElement).value).toBe("45");
      expect((screen.getByLabelText("Min instances") as HTMLInputElement).value).toBe("1");
      expect((screen.getByLabelText("Max instances") as HTMLInputElement).value).toBe("8");
      expect(screen.getByRole("combobox", { name: "Invocation auth" }).textContent).toContain("IAM");
    });

    it("sends only the settings the form edits, leaving schedules and triggers out of the mask", async () => {
      const schedules = [{ name: "nightly", cron: "0 3 * * *", method: "POST", path: "/run" }];
      const triggers = [
        { name: "orders", type: TRIGGER_PUBSUB, topic: "orders", subscription: "s", batchSize: 5, path: "/events" },
      ];
      const user = userEvent.setup();
      const apiClients = renderSettings(
        {},
        fnWithSettings({
          concurrency: 1,
          timeoutSeconds: 30,
          scaling: { minInstances: 0, maxInstances: 10 },
          schedules,
          triggers,
        }),
      );

      await setNumber(user, "Concurrency", "5");
      await setNumber(user, "Timeout (seconds)", "60");
      await setNumber(user, "Min instances", "1");
      await setNumber(user, "Max instances", "20");
      await user.click(screen.getByRole("combobox", { name: "Invocation auth" }));
      await user.click(await screen.findByRole("option", { name: /^Public/ }));
      await user.click(screen.getByRole("button", { name: "Save settings" }));

      await waitFor(() =>
        expect(apiClients.functionAdmin.updateFunction).toHaveBeenCalledWith({
          ...target,
          resource: {
            settings: {
              displayName: "Hello",
              concurrency: 5,
              timeoutSeconds: 60,
              scaling: { minInstances: 1, maxInstances: 20 },
              invocationAuth: FunctionAuth.PUBLIC,
              resources: undefined,
            },
          },
          updateMask: {
            paths: [
              "settings.display_name",
              "settings.concurrency",
              "settings.timeout_seconds",
              "settings.scaling",
              "settings.invocation_auth",
              "settings.resources",
            ],
          },
        }),
      );
      expect(await screen.findByText("Settings updated")).toBeTruthy();
    });

    it("disables Save while the display name is empty", async () => {
      const user = userEvent.setup();
      renderSettings();

      await user.clear(await screen.findByLabelText("Display name"));

      expect((screen.getByRole("button", { name: "Save settings" }) as HTMLButtonElement).disabled).toBe(true);
    });

    it("toasts the server's error when the update fails", async () => {
      const updateFunction = vi.fn().mockRejectedValue(new Error("max below min"));
      const user = userEvent.setup();
      renderSettings({ functionAdmin: { updateFunction } });

      await user.type(await screen.findByLabelText("Display name"), "x");
      await user.click(screen.getByRole("button", { name: "Save settings" }));

      expect(await screen.findByText(/max below min/)).toBeTruthy();
    });

    it("keeps Save off until a field differs from the stored settings", async () => {
      const user = userEvent.setup();
      renderSettings();

      const save = (await screen.findByRole("button", { name: "Save settings" })) as HTMLButtonElement;
      expect(save.disabled).toBe(true);
      await user.type(screen.getByLabelText("Display name"), "x");
      expect(save.disabled).toBe(false);
    });
  });

  describe("resources", () => {
    it("edits resources and sends them with the settings", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings(
        {},
        fnWithSettings({ resources: { requests: { cpu: "100m", memory: "128Mi" } } }),
      );

      const cpuRequest = (await screen.findByLabelText("CPU request")) as HTMLInputElement;
      expect(cpuRequest.value).toBe("100m");
      await user.clear(cpuRequest);
      await user.type(cpuRequest, "250m");
      await user.type(screen.getByLabelText("Memory limit"), "512Mi");
      await user.click(screen.getByRole("button", { name: "Save settings" }));

      await waitFor(() =>
        expect(apiClients.functionAdmin.updateFunction).toHaveBeenCalledWith(
          expect.objectContaining({
            resource: expect.objectContaining({
              settings: expect.objectContaining({
                resources: { requests: { cpu: "250m", memory: "128Mi" }, limits: { cpu: "", memory: "512Mi" } },
              }),
            }),
            updateMask: expect.objectContaining({ paths: expect.arrayContaining(["settings.resources"]) }),
          }),
        ),
      );
    });

    it("omits resources when every quantity is cleared", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings({}, fnWithSettings({ resources: { requests: { cpu: "100m", memory: "" } } }));

      await user.clear(await screen.findByLabelText("CPU request"));
      await user.click(screen.getByRole("button", { name: "Save settings" }));

      await waitFor(() =>
        expect(apiClients.functionAdmin.updateFunction).toHaveBeenCalledWith(
          expect.objectContaining({
            resource: expect.objectContaining({ settings: expect.objectContaining({ resources: undefined }) }),
            updateMask: expect.objectContaining({ paths: expect.arrayContaining(["settings.resources"]) }),
          }),
        ),
      );
    });
  });

  it("scopes the custom domains section to the function", async () => {
    const apiClients = renderSettings();

    expect(await screen.findByText(/no custom domains/i)).toBeTruthy();
    expect(apiClients.routing.listCustomDomains).toHaveBeenCalledWith(
      expect.objectContaining({ projectId: PROJECT_ID, environmentId: ENV_ID, functionId: FN_ID }),
    );
  });

  describe("delete", () => {
    async function openDeleteDialog(user: ReturnType<typeof userEvent.setup>) {
      await user.click(await screen.findByRole("button", { name: "Delete function" }));
      return screen.findByRole("alertdialog");
    }

    it("deletes only after the function ID is typed, then returns to the list", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings();

      const dialog = await openDeleteDialog(user);
      const confirm = within(dialog).getByRole("button", { name: "Delete function" }) as HTMLButtonElement;
      expect(confirm.disabled).toBe(true);
      await user.type(within(dialog).getByLabelText("Type the function name (Hello) to confirm"), "Hello");
      expect(confirm.disabled).toBe(false);
      await user.click(confirm);

      await waitFor(() => expect(apiClients.functionAdmin.deleteFunction).toHaveBeenCalledWith(target));
      await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(FUNCTIONS_ROUTE));
    });

    it("toasts the server's error and stays on the page when delete fails", async () => {
      const deleteFunction = vi.fn().mockRejectedValue(new Error("still referenced"));
      const user = userEvent.setup();
      renderSettings({ functionAdmin: { deleteFunction } });

      const dialog = await openDeleteDialog(user);
      await user.type(within(dialog).getByLabelText("Type the function name (Hello) to confirm"), "Hello");
      await user.click(within(dialog).getByRole("button", { name: "Delete function" }));

      expect(await screen.findByText(/still referenced/)).toBeTruthy();
      expect(screen.getByTestId("location").textContent).toBe(`${FN_ROUTE}/settings`);
    });
  });
});
