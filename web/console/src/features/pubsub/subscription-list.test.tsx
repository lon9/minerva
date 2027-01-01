import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  createMockApiClients,
  DELETING,
  PROJECT_ID,
  PUBSUB_ROUTE,
  renderPubSub,
  SUB_ID,
  subscription,
  TOPIC_ID,
  topic,
} from "./test-fixtures";

const SUBSCRIPTIONS_ROUTE = `${PUBSUB_ROUTE}/subscriptions`;

const withData = (subscriptions: unknown[] = [], topics: unknown[] = [topic()]) =>
  createMockApiClients({
    listTopics: vi.fn().mockResolvedValue({ topics, nextPageToken: "" }),
    listSubscriptions: vi.fn().mockResolvedValue({ subscriptions, nextPageToken: "" }),
  });

async function chooseRowAction(user: ReturnType<typeof userEvent.setup>, item: string): Promise<void> {
  await user.click((await screen.findAllByRole("button", { name: /^Actions for / }))[0]);
  await user.click(await screen.findByRole("menuitem", { name: item }));
}

describe("SubscriptionList", () => {
  // A test that ends with a Radix Select or Dialog open leaves its body lock behind, which unmount cleanup does not always undo.
  beforeEach(() => {
    document.body.style.pointerEvents = "";
  });

  it("shows when each subscription was created", async () => {
    renderPubSub(withData([subscription({ createTime: { seconds: 1_700_000_000n, nanos: 0 } })]), SUBSCRIPTIONS_ROUTE);

    await screen.findByText("billing");
    const table = within(screen.getByRole("table"));
    expect(table.getByRole("columnheader", { name: /Created/ })).toBeTruthy();
    expect(table.getByText((_, el) => el?.tagName === "TIME")).toBeTruthy();
  });

  it("narrows the list with the status filter", async () => {
    const user = userEvent.setup();
    renderPubSub(
      withData([subscription(), subscription({ subscriptionId: "y", name: "audit", status: DELETING })]),
      SUBSCRIPTIONS_ROUTE,
    );

    expect(await screen.findByText("2 of 2")).toBeTruthy();
    await user.selectOptions(screen.getByRole("combobox", { name: "State" }), "deleting");

    expect(screen.getByText("audit")).toBeTruthy();
    expect(screen.queryByText("billing")).toBeNull();
    expect(screen.getByText("1 of 2")).toBeTruthy();
  });

  it("keeps the tab links on the PubSub base path while the Subscriptions tab is open", async () => {
    const clients = withData([subscription()]);

    renderPubSub(clients, SUBSCRIPTIONS_ROUTE);

    await screen.findByText("billing");
    const tabs = within(screen.getByRole("navigation", { name: "Pub/Sub sections" }));
    expect(tabs.getByRole("link", { name: "Subscriptions" }).getAttribute("href")).toBe(SUBSCRIPTIONS_ROUTE);
    expect(tabs.getByRole("link", { name: "Topics" }).getAttribute("href")).toBe(PUBSUB_ROUTE);
  });

  it("lists subscriptions with their topic name, ack wait and max deliveries", async () => {
    const clients = withData([subscription()]);

    renderPubSub(clients, SUBSCRIPTIONS_ROUTE);

    expect(await screen.findByText("billing")).toBeTruthy();
    expect(await screen.findByText("orders")).toBeTruthy();
    expect(screen.getByText("30 s")).toBeTruthy();
    expect(screen.getByText("5")).toBeTruthy();
    expect(clients.pubsub.listSubscriptions).toHaveBeenCalledWith(expect.objectContaining({ projectId: PROJECT_ID }));
  });

  it("shows an empty state when there are no subscriptions", async () => {
    renderPubSub(withData(), SUBSCRIPTIONS_ROUTE);

    expect(await screen.findByText("No subscriptions yet")).toBeTruthy();
  });

  it("creates a subscription on the chosen topic", async () => {
    const user = userEvent.setup();
    const clients = withData();
    renderPubSub(clients, SUBSCRIPTIONS_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Create subscription" }));
    const dialog = await screen.findByRole("dialog");
    const create = within(dialog).getByRole("button", { name: "Create" });
    expect((create as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(dialog).getByRole("combobox", { name: "Topic" }));
    await user.click(await screen.findByRole("option", { name: "orders" }));
    await user.type(within(dialog).getByLabelText("Subscription name"), "billing");
    await user.click(create);

    await waitFor(() =>
      expect(clients.pubsub.createSubscription).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        topicId: TOPIC_ID,
        name: "billing",
      }),
    );
    expect(await screen.findByText("Subscription created")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("does not offer a topic that is being deleted", async () => {
    const user = userEvent.setup();
    renderPubSub(withData([], [topic({ status: DELETING })]), SUBSCRIPTIONS_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Create subscription" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("combobox", { name: "Topic" }));

    expect(screen.queryByRole("option", { name: "orders" })).toBeNull();
  });

  it("deletes a subscription only after its name is typed", async () => {
    const user = userEvent.setup();
    const clients = withData([subscription()]);
    renderPubSub(clients, SUBSCRIPTIONS_ROUTE);

    await chooseRowAction(user, "Delete");
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByLabelText("Type the subscription name (billing) to confirm"), "billing");
    await user.click(within(dialog).getByRole("button", { name: "Delete subscription" }));

    await waitFor(() =>
      expect(clients.pubsub.deleteSubscription).toHaveBeenCalledWith({ projectId: PROJECT_ID, subscriptionId: SUB_ID }),
    );
    expect(await screen.findByText("Subscription deleted")).toBeTruthy();
  });

  it("sends only the changed delivery setting with the etag that was read", async () => {
    const user = userEvent.setup();
    const clients = withData([subscription()]);
    renderPubSub(clients, SUBSCRIPTIONS_ROUTE);

    await chooseRowAction(user, "Edit");
    const dialog = await screen.findByRole("dialog");
    const maxDeliver = within(dialog).getByLabelText("Max deliveries");
    expect((maxDeliver as HTMLInputElement).value).toBe("5");
    await user.clear(maxDeliver);
    await user.type(maxDeliver, "9");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(clients.pubsub.updateSubscription).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        subscriptionId: SUB_ID,
        resource: { etag: "sub-etag-1", maxDeliver: 9 },
        updateMask: { paths: ["max_deliver"] },
      }),
    );
    expect(await screen.findByText("Subscription updated")).toBeTruthy();
  });

  it("disables editing a subscription that is being deleted", async () => {
    const user = userEvent.setup();
    renderPubSub(withData([subscription({ status: DELETING })]), SUBSCRIPTIONS_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Actions for billing" }));
    const menuItem = await screen.findByRole("menuitem", { name: "Edit" });

    expect(menuItem.getAttribute("aria-disabled")).toBe("true");
  });
});
