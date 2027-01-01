import { Code, ConnectError } from "@connectrpc/connect";
import { FunctionAuth } from "@minerva/api-client";
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { publishNotification } from "../../lib/live-refetch";
import {
  createMockApiClients,
  ENV_ID,
  FN_ID,
  FN_PARAM,
  FN_ROUTE,
  fn,
  fnWithSettings,
  PROJECT_ID,
  renderFunctions,
  TRIGGER_PUBSUB,
} from "./test-fixtures";

const target = { projectId: PROJECT_ID, environmentId: ENV_ID, functionId: FN_ID };
const timestamp = (seconds: number) => ({ seconds: BigInt(seconds), nanos: 0 });

function renderDetail(apiClients = createMockApiClients(), route = FN_ROUTE) {
  return renderFunctions(apiClients, route);
}

function withGetFunction(value: unknown) {
  return createMockApiClients({ functionAdmin: { getFunction: vi.fn().mockResolvedValue(value) } });
}

describe("FunctionDetail", () => {
  it("loads the function named by the URL and shows its header", async () => {
    const apiClients = renderDetail();

    expect(await screen.findByRole("heading", { name: "Hello", level: 1 })).toBeTruthy();
    expect(screen.getByText("Ready")).toBeTruthy();
    expect(screen.getAllByRole("link", { name: "https://hello.apps.example.com" }).length).toBeGreaterThan(0);
    expect(apiClients.functionAdmin.getFunction).toHaveBeenCalledWith(target);
  });

  it("links one tab per section, each with its own URL", async () => {
    renderDetail();

    await screen.findByRole("heading", { name: "Hello" });
    const tabs = screen.getByRole("navigation", { name: "Function sections" });

    const hrefs = Array.from(tabs.querySelectorAll("a")).map((a) => [a.textContent, a.getAttribute("href")]);
    expect(hrefs).toEqual([
      ["Overview", FN_ROUTE],
      ["Versions", `${FN_ROUTE}/versions`],
      ["Triggers", `${FN_ROUTE}/triggers`],
      ["Invoke", `${FN_ROUTE}/invoke`],
      ["Logs", `${FN_ROUTE}/logs`],
      ["Settings", `${FN_ROUTE}/settings`],
    ]);
    expect(screen.getByRole("link", { name: "Overview" }).getAttribute("aria-current")).toBe("page");
  });

  it("rewrites a stale name to the canonical URL, keeping the tab", async () => {
    renderDetail(createMockApiClients(), `${FN_ROUTE.replace(FN_PARAM, `old-name-${FN_ID}`)}/versions?x=1`);

    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`${FN_ROUTE}/versions?x=1`));
  });

  it("shows a not-found page when the function does not exist", async () => {
    const getFunction = vi.fn().mockRejectedValue(new ConnectError("gone", Code.NotFound));
    renderDetail(createMockApiClients({ functionAdmin: { getFunction } }));

    expect(await screen.findByText("Page not found")).toBeTruthy();
  });

  it("offers a retry when the function fails to load", async () => {
    const getFunction = vi.fn().mockRejectedValueOnce(new Error("boom")).mockResolvedValue(fn());
    const user = userEvent.setup();
    renderDetail(createMockApiClients({ functionAdmin: { getFunction } }));

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("heading", { name: "Hello" })).toBeTruthy();
  });

  it("refetches when a notification names the function", async () => {
    const apiClients = renderDetail();
    await screen.findByRole("heading", { name: "Hello" });

    act(() => publishNotification({ function_id: FN_ID }));

    await waitFor(() => expect(apiClients.functionAdmin.getFunction).toHaveBeenCalledTimes(2));
  });

  describe("overview", () => {
    it("summarises invocation, version, concurrency, timeout and scaling", async () => {
      renderDetail(
        withGetFunction(
          fnWithSettings({
            invocationAuth: FunctionAuth.PUBLIC,
            concurrency: 5,
            timeoutSeconds: 60,
            scaling: { minInstances: 1, maxInstances: 20 },
          }),
        ),
      );

      expect(await screen.findByText("Public")).toBeTruthy();
      expect(screen.getByText("fnv-2")).toBeTruthy();
      expect(screen.getByText("5")).toBeTruthy();
      expect(screen.getByText("60 s")).toBeTruthy();
      expect(screen.getByText("1–20 instances")).toBeTruthy();
    });

    it("says so when nothing is deployed", async () => {
      renderDetail(withGetFunction(fn({ activeVersionRef: "" })));

      expect(await screen.findByText("None deployed")).toBeTruthy();
      expect(screen.getByText("No active version")).toBeTruthy();
    });

    it("flags triggers that are not running and messages that were dropped", async () => {
      const triggers = [
        { name: "orders", type: TRIGGER_PUBSUB, topic: "orders", subscription: "orders-fn", batchSize: 1, path: "/" },
        { name: "audit", type: TRIGGER_PUBSUB, topic: "audit", subscription: "audit-fn", batchSize: 1, path: "/" },
        { name: "fresh", type: TRIGGER_PUBSUB, topic: "fresh", subscription: "fresh-fn", batchSize: 1, path: "/" },
      ];
      renderDetail(
        withGetFunction(
          fnWithSettings(
            { triggers },
            {
              triggerStatuses: [
                {
                  name: "orders",
                  state: "SubscriptionNotFound",
                  message: "no active subscription",
                  lastTransitionTime: timestamp(1000),
                },
                {
                  name: "audit",
                  state: "Running",
                  message: "",
                  lastTransitionTime: timestamp(1000),
                  lastDroppedTime: timestamp(1_700_000_000),
                },
              ],
            },
          ),
        ),
      );

      expect(await screen.findByText(/orders: SubscriptionNotFound \(no active subscription\)/)).toBeTruthy();
      expect(screen.getByText(/audit: a message ran out of deliveries and was dropped/)).toBeTruthy();
      expect(screen.queryByText(/fresh:/)).toBeNull();
    });

    it("shows no trigger problems when every trigger is running", async () => {
      renderDetail(
        withGetFunction(
          fnWithSettings(
            {
              triggers: [
                { name: "orders", type: TRIGGER_PUBSUB, topic: "orders", subscription: "s", batchSize: 1, path: "/" },
              ],
            },
            { triggerStatuses: [{ name: "orders", state: "Running", message: "" }] },
          ),
        ),
      );

      expect(await screen.findByText("Every trigger is running.")).toBeTruthy();
      expect(screen.queryByText(/orders:/)).toBeNull();
    });

    it("lists the reported conditions", async () => {
      renderDetail(
        withGetFunction(
          fn({ conditions: [{ type: "Ready", status: "False", reason: "Progressing", message: "rolling out" }] }),
        ),
      );

      expect(await screen.findByText(/Ready: False \(Progressing: rolling out\)/)).toBeTruthy();
    });
  });
});
