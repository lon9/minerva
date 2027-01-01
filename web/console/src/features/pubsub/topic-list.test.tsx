import { Code, ConnectError } from "@connectrpc/connect";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import {
  createMockApiClients,
  DELETING,
  PROJECT_ID,
  PUBSUB_ROUTE,
  renderPubSub,
  TOPIC_ID,
  topic,
} from "./test-fixtures";

const withTopics = (...topics: unknown[]) =>
  createMockApiClients({ listTopics: vi.fn().mockResolvedValue({ topics, nextPageToken: "" }) });

async function chooseRowAction(user: ReturnType<typeof userEvent.setup>, item: string): Promise<void> {
  await user.click((await screen.findAllByRole("button", { name: /^Actions for / }))[0]);
  await user.click(await screen.findByRole("menuitem", { name: item }));
}

describe("TopicList", () => {
  it("shows when each topic was created", async () => {
    renderPubSub(withTopics(topic({ createTime: { seconds: 1_700_000_000n, nanos: 0 } })));

    await screen.findByRole("link", { name: "orders" });
    const table = within(screen.getByRole("table"));
    expect(table.getByRole("columnheader", { name: /Created/ })).toBeTruthy();
    expect(table.getByText((_, el) => el?.tagName === "TIME")).toBeTruthy();
  });

  it("lists the project's topics with state, retention and size", async () => {
    const clients = withTopics(topic(), topic({ topicId: "x", name: "events", status: DELETING }));

    renderPubSub(clients);

    expect(await screen.findByRole("link", { name: "orders" })).toBeTruthy();
    expect(screen.getByText("events")).toBeTruthy();
    const table = within(screen.getByRole("table"));
    expect(table.getByText("Active")).toBeTruthy();
    expect(table.getByText("Deleting")).toBeTruthy();
    expect(screen.getAllByText("7 days")).toHaveLength(2);
    expect(screen.getAllByText("1.0 GiB")).toHaveLength(2);
    expect(clients.pubsub.listTopics).toHaveBeenCalledWith(expect.objectContaining({ projectId: PROJECT_ID }));
  });

  it("narrows the list with the status filter", async () => {
    const user = userEvent.setup();
    renderPubSub(withTopics(topic(), topic({ topicId: "x", name: "events", status: DELETING })));

    expect(await screen.findByText("2 of 2")).toBeTruthy();
    await user.selectOptions(screen.getByRole("combobox", { name: "State" }), "deleting");

    expect(screen.getByText("events")).toBeTruthy();
    expect(screen.queryByText("orders")).toBeNull();
    expect(screen.getByText("1 of 2")).toBeTruthy();
  });

  it("shows project usage in the header", async () => {
    renderPubSub(withTopics());

    expect(await screen.findByText("7 messages · 2.0 KiB retained · 3 connections")).toBeTruthy();
  });

  it("shows how many topics and subscriptions are used against the project limits", async () => {
    renderPubSub(withTopics());

    expect(await screen.findByText("Topics 3 / 20 · Subscriptions 7 / 100")).toBeTruthy();
  });

  it("keeps the page usable when the limits cannot be read", async () => {
    const clients = createMockApiClients({
      listTopics: vi.fn().mockResolvedValue({ topics: [], nextPageToken: "" }),
      getLimits: vi.fn().mockRejectedValue(new ConnectError("denied", Code.PermissionDenied)),
    });

    renderPubSub(clients);

    expect(await screen.findByText("7 messages · 2.0 KiB retained · 3 connections")).toBeTruthy();
    expect(screen.queryByText(/Topics \d+ \/ \d+/)).toBeNull();
  });

  it("links a topic name to its message page", async () => {
    renderPubSub(withTopics(topic()));

    const link = await screen.findByRole("link", { name: "orders" });

    expect(link.getAttribute("href")).toBe(`${PUBSUB_ROUTE}/topics/orders-${TOPIC_ID}`);
  });

  it("shows an empty state when there are no topics", async () => {
    renderPubSub(withTopics());

    expect(await screen.findByText("No topics yet")).toBeTruthy();
  });

  it("shows a retryable error when topics fail to load", async () => {
    const clients = createMockApiClients({
      listTopics: vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable)),
    });

    renderPubSub(clients);

    expect(await screen.findByText("Could not load topics")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("filters topics by name through the URL", async () => {
    const user = userEvent.setup();
    renderPubSub(withTopics(topic(), topic({ topicId: "x", name: "events" })));
    await screen.findByText("events");

    await user.type(screen.getByRole("searchbox", { name: "Filter topics" }), "ord");

    expect(screen.queryByText("events")).toBeNull();
    expect(screen.getByTestId("location").textContent).toContain("q=ord");
  });

  it("creates a topic from the dialog and confirms with a toast", async () => {
    const user = userEvent.setup();
    const clients = withTopics();
    renderPubSub(clients);

    await user.click(await screen.findByRole("button", { name: "Create topic" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Topic name"), " events ");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.pubsub.createTopic).toHaveBeenCalledWith({ projectId: PROJECT_ID, name: "events" }),
    );
    expect(await screen.findByText("Topic created")).toBeTruthy();
  });

  it("keeps the dialog open and shows the server's reason when creation fails", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      createTopic: vi.fn().mockRejectedValue(new ConnectError("name taken", Code.AlreadyExists)),
    });
    renderPubSub(clients);

    await user.click(await screen.findByRole("button", { name: "Create topic" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Topic name"), "orders");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByText(/name taken/)).toBeTruthy();
  });

  it("deletes a topic only after its name is typed", async () => {
    const user = userEvent.setup();
    const clients = withTopics(topic());
    renderPubSub(clients);

    await chooseRowAction(user, "Delete");
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "Delete topic" });
    expect((confirm as HTMLButtonElement).disabled).toBe(true);
    await user.type(within(dialog).getByLabelText("Type the topic name (orders) to confirm"), "orders");
    await user.click(confirm);

    await waitFor(() =>
      expect(clients.pubsub.deleteTopic).toHaveBeenCalledWith({ projectId: PROJECT_ID, topicId: TOPIC_ID }),
    );
    expect(await screen.findByText("Topic deleted")).toBeTruthy();
  });

  it("disables deleting a topic that is already being deleted", async () => {
    const user = userEvent.setup();
    renderPubSub(withTopics(topic({ status: DELETING })));

    await user.click(await screen.findByRole("button", { name: "Actions for orders" }));
    const menuItem = await screen.findByRole("menuitem", { name: "Delete" });

    expect(menuItem.getAttribute("aria-disabled")).toBe("true");
  });

  it("does not link a topic that is not active", async () => {
    renderPubSub(withTopics(topic({ status: DELETING })));

    await screen.findByText("orders");

    expect(screen.queryByRole("link", { name: "orders" })).toBeNull();
  });

  it("sends only the changed limit with the etag that was read", async () => {
    const user = userEvent.setup();
    const clients = withTopics(topic());
    renderPubSub(clients);

    await chooseRowAction(user, "Edit");
    const dialog = await screen.findByRole("dialog");
    const retention = within(dialog).getByLabelText("Retention (days)");
    expect((retention as HTMLInputElement).value).toBe("7");
    await user.clear(retention);
    await user.type(retention, "14");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(clients.pubsub.updateTopic).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        topicId: TOPIC_ID,
        resource: { etag: "topic-etag-1", retentionSeconds: 1209600n },
        updateMask: { paths: ["retention_seconds"] },
      }),
    );
    expect(await screen.findByText("Topic updated")).toBeTruthy();
  });

  it("does not offer Save until a limit has changed", async () => {
    const user = userEvent.setup();
    renderPubSub(withTopics(topic()));

    await chooseRowAction(user, "Edit");
    const dialog = await screen.findByRole("dialog");

    expect((within(dialog).getByRole("button", { name: "Save" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("keeps the dialog open and shows the reason when the topic changed in the meantime", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      listTopics: vi.fn().mockResolvedValue({ topics: [topic()], nextPageToken: "" }),
      updateTopic: vi.fn().mockRejectedValue(new ConnectError("etag mismatch", Code.Aborted)),
    });
    renderPubSub(clients);

    await chooseRowAction(user, "Edit");
    const dialog = await screen.findByRole("dialog");
    const maxBytes = within(dialog).getByLabelText("Max size (bytes)");
    await user.clear(maxBytes);
    await user.type(maxBytes, "2048");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    expect(await within(dialog).findByText(/etag mismatch/)).toBeTruthy();
  });

  it("disables editing a topic that is being deleted", async () => {
    const user = userEvent.setup();
    renderPubSub(withTopics(topic({ status: DELETING })));

    await user.click(await screen.findByRole("button", { name: "Actions for orders" }));
    const menuItem = await screen.findByRole("menuitem", { name: "Edit" });

    expect(menuItem.getAttribute("aria-disabled")).toBe("true");
  });
});
