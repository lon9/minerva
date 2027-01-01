import { FunctionAuth } from "@minerva/api-client";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { createMockApiClients, FN_ROUTE, fn, fnWithSettings, renderFunctions, TRIGGER_PUBSUB } from "./test-fixtures";

function renderTriggers(overrides: Record<string, Record<string, unknown>> = {}, fnValue: unknown = fn()) {
  return renderFunctions(
    createMockApiClients({
      ...overrides,
      functionAdmin: { getFunction: vi.fn().mockResolvedValue(fnValue), ...overrides.functionAdmin },
    }),
    `${FN_ROUTE}/triggers`,
  );
}

const nightly = {
  name: "nightly",
  cron: "0 3 * * *",
  method: "POST",
  path: "/run",
  headers: { "X-Job": "1" },
  body: "{}",
};
const stale = { name: "stale", cron: "*/5 * * * *", method: "GET", path: "/gc", headers: {}, body: "" };
const orders = {
  name: "orders",
  type: TRIGGER_PUBSUB,
  topic: "orders",
  subscription: "orders-fn",
  batchSize: 1,
  path: "/",
};
const old = { name: "stale", type: TRIGGER_PUBSUB, topic: "old", subscription: "old-fn", batchSize: 1, path: "/" };

async function replaceText(user: ReturnType<typeof userEvent.setup>, label: string, value: string) {
  const input = await screen.findByLabelText(label);
  await user.clear(input);
  await user.type(input, value);
}

describe("FunctionTriggersTab", () => {
  describe("schedules", () => {
    it("adds, edits and removes schedules, keeping headers and body of untouched fields", async () => {
      const user = userEvent.setup();
      const apiClients = renderTriggers({}, fnWithSettings({ schedules: [nightly, stale] }));

      await replaceText(user, "Schedule 1 cron", "0 4 * * *");
      await user.click(screen.getByRole("button", { name: "Remove schedule 2" }));
      await user.click(screen.getByRole("button", { name: "Add schedule" }));
      await user.type(screen.getByLabelText("Schedule 2 name"), "hourly");
      await user.type(screen.getByLabelText("Schedule 2 cron"), "0 * * * *");
      await replaceText(user, "Schedule 2 path", "/tick");
      await user.click(screen.getByRole("button", { name: "Save triggers" }));

      await waitFor(() =>
        expect(apiClients.functionAdmin.updateFunction).toHaveBeenCalledWith(
          expect.objectContaining({
            resource: expect.objectContaining({
              settings: expect.objectContaining({
                schedules: [
                  { ...nightly, cron: "0 4 * * *" },
                  { name: "hourly", cron: "0 * * * *", method: "POST", path: "/tick", headers: {}, body: "" },
                ],
              }),
            }),
            updateMask: { paths: ["settings.schedules", "settings.triggers"] },
          }),
        ),
      );
      expect(await screen.findByText("Triggers updated")).toBeTruthy();
    });

    it("edits a schedule's headers and body, dropping blank and malformed header lines", async () => {
      const user = userEvent.setup();
      const apiClients = renderTriggers({}, fnWithSettings({ schedules: [nightly] }));

      const headers = (await screen.findByLabelText("Schedule 1 headers")) as HTMLTextAreaElement;
      expect(headers.value).toBe("X-Job: 1");
      await user.clear(headers);
      await user.type(headers, "X-Job: 2{Enter}{Enter}no colon here{Enter}Content-Type: application/json: v2");
      const body = screen.getByLabelText("Schedule 1 body");
      await user.clear(body);
      await user.type(body, '{{"run":true}');
      await user.click(screen.getByRole("button", { name: "Save triggers" }));

      await waitFor(() =>
        expect(apiClients.functionAdmin.updateFunction).toHaveBeenCalledWith(
          expect.objectContaining({
            resource: expect.objectContaining({
              settings: expect.objectContaining({
                schedules: [
                  {
                    ...nightly,
                    headers: { "X-Job": "2", "Content-Type": "application/json: v2" },
                    body: '{"run":true}',
                  },
                ],
              }),
            }),
            updateMask: { paths: ["settings.schedules", "settings.triggers"] },
          }),
        ),
      );
    });

    it("shows the remaining schedule's own headers after an earlier schedule is removed", async () => {
      const user = userEvent.setup();
      const first = { ...nightly, name: "first", headers: { "X-A": "1" } };
      const second = { ...nightly, name: "second", headers: { "X-B": "2" } };
      renderTriggers({}, fnWithSettings({ schedules: [first, second] }));

      await user.click(await screen.findByRole("button", { name: "Remove schedule 1" }));

      expect(((await screen.findByLabelText("Schedule 1 headers")) as HTMLTextAreaElement).value).toBe("X-B: 2");
    });
  });

  describe("PubSub triggers", () => {
    it("adds, edits and removes triggers", async () => {
      const user = userEvent.setup();
      const apiClients = renderTriggers({}, fnWithSettings({ triggers: [orders, old] }));

      await replaceText(user, "Trigger 1 batch size", "10");
      await user.click(screen.getByRole("button", { name: "Remove trigger 2" }));
      await user.click(screen.getByRole("button", { name: "Add trigger" }));
      await user.type(screen.getByLabelText("Trigger 2 name"), "audit");
      await user.type(screen.getByLabelText("Trigger 2 topic"), "audit-events");
      await user.type(screen.getByLabelText("Trigger 2 subscription"), "audit-fn");
      await replaceText(user, "Trigger 2 path", "/audit");
      await user.click(screen.getByRole("button", { name: "Save triggers" }));

      await waitFor(() =>
        expect(apiClients.functionAdmin.updateFunction).toHaveBeenCalledWith(
          expect.objectContaining({
            resource: expect.objectContaining({
              settings: expect.objectContaining({
                triggers: [
                  { ...orders, batchSize: 10 },
                  {
                    name: "audit",
                    type: TRIGGER_PUBSUB,
                    topic: "audit-events",
                    subscription: "audit-fn",
                    batchSize: 1,
                    path: "/audit",
                  },
                ],
              }),
            }),
            updateMask: { paths: ["settings.schedules", "settings.triggers"] },
          }),
        ),
      );
    });
  });

  it("leaves the other settings out of the update", async () => {
    const user = userEvent.setup();
    const settings = {
      displayName: "Hello",
      invocationAuth: FunctionAuth.PUBLIC,
      concurrency: 4,
      timeoutSeconds: 90,
      scaling: { minInstances: 2, maxInstances: 6 },
      resources: { requests: { cpu: "100m", memory: "128Mi" } },
    };
    const apiClients = renderTriggers({}, fnWithSettings(settings));

    await user.click(await screen.findByRole("button", { name: "Add schedule" }));
    await user.click(screen.getByRole("button", { name: "Save triggers" }));

    await waitFor(() =>
      expect(apiClients.functionAdmin.updateFunction).toHaveBeenCalledWith(
        expect.objectContaining({
          resource: expect.objectContaining({ settings: expect.not.objectContaining({ displayName: "Hello" }) }),
          updateMask: { paths: ["settings.schedules", "settings.triggers"] },
        }),
      ),
    );
  });

  it("toasts the server's error when the update fails", async () => {
    const updateFunction = vi.fn().mockRejectedValue(new Error("duplicate trigger name"));
    const user = userEvent.setup();
    renderTriggers({ functionAdmin: { updateFunction } });

    await user.click(await screen.findByRole("button", { name: "Save triggers" }));

    expect(await screen.findByText(/duplicate trigger name/)).toBeTruthy();
  });
});
