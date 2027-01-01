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
  SUB_ID,
  subscription,
  TOPIC_ID,
  TOPIC_ROUTE,
  topic,
} from "./test-fixtures";

const encode = (text: string) => new TextEncoder().encode(text);

describe("TopicDetail", () => {
  it("loads the topic named by the URL and links back to the list", async () => {
    const clients = createMockApiClients();

    renderPubSub(clients, TOPIC_ROUTE);

    expect(await screen.findByRole("heading", { name: "orders", level: 1 })).toBeTruthy();
    expect(clients.pubsub.getTopic).toHaveBeenCalledWith({ projectId: PROJECT_ID, topicId: TOPIC_ID });
    expect(screen.getByRole("link", { name: /Pub\/Sub/ }).getAttribute("href")).toBe(PUBSUB_ROUTE);
  });

  it("rewrites a stale name to the canonical URL", async () => {
    renderPubSub(createMockApiClients(), `${PUBSUB_ROUTE}/topics/old-name-${TOPIC_ID}?x=1`);

    await screen.findByRole("heading", { name: "orders" });

    expect(screen.getByTestId("location").textContent).toBe(`${TOPIC_ROUTE}?x=1`);
  });

  it("shows not-found for an id that does not exist", async () => {
    const clients = createMockApiClients({
      getTopic: vi.fn().mockRejectedValue(new ConnectError("nope", Code.NotFound)),
    });

    renderPubSub(clients, TOPIC_ROUTE);

    expect(await screen.findByRole("heading", { name: /not found/i })).toBeTruthy();
  });

  it("does not offer messages for a topic that is not active", async () => {
    const clients = createMockApiClients({ getTopic: vi.fn().mockResolvedValue(topic({ status: DELETING })) });

    renderPubSub(clients, TOPIC_ROUTE);

    expect(await screen.findByText(/only .* active topic/i)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Publish" })).toBeNull();
  });

  it("publishes the payload and headers and reports the sequence", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderPubSub(clients, TOPIC_ROUTE);

    await user.type(await screen.findByLabelText("Payload"), "hello");
    await user.type(screen.getByLabelText(/Headers/), "kind: test{enter}trace=abc");
    await user.click(screen.getByRole("button", { name: "Publish" }));

    await waitFor(() =>
      expect(clients.pubsub.publishMessage).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        topicId: TOPIC_ID,
        data: encode("hello"),
        headers: { kind: "test", trace: "abc" },
      }),
    );
    expect(await screen.findByText("Published as sequence 42")).toBeTruthy();
  });

  it("rejects a header line without a name before calling the API", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderPubSub(clients, TOPIC_ROUTE);

    await user.type(await screen.findByLabelText("Payload"), "hello");
    await user.type(screen.getByLabelText(/Headers/), "no-separator");
    await user.click(screen.getByRole("button", { name: "Publish" }));

    expect(await screen.findByText(/Invalid header "no-separator"/)).toBeTruthy();
    expect(clients.pubsub.publishMessage).not.toHaveBeenCalled();
  });

  it("peeks at the topic's retained messages and shows them in a table", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      peekMessages: vi.fn().mockResolvedValue({
        ackFloorSequence: 0n,
        messages: [
          { sequence: 7n, publishTime: { seconds: 1700000000n }, headers: { kind: "test" }, data: encode("payload-7") },
        ],
      }),
    });
    renderPubSub(clients, TOPIC_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Load messages" }));

    expect(await screen.findByText("payload-7")).toBeTruthy();
    expect(screen.getByText("kind: test")).toBeTruthy();
    expect(clients.pubsub.peekMessages).toHaveBeenCalledWith({
      projectId: PROJECT_ID,
      topicId: TOPIC_ID,
      subscriptionId: "",
      limit: 20,
    });
  });

  it("peeks as a subscription and reports where it has acknowledged up to", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      listSubscriptions: vi.fn().mockResolvedValue({ subscriptions: [subscription()], nextPageToken: "" }),
      peekMessages: vi.fn().mockResolvedValue({ ackFloorSequence: 5n, messages: [] }),
    });
    renderPubSub(clients, TOPIC_ROUTE);

    await user.click(await screen.findByRole("combobox", { name: "View as" }));
    await user.click(await screen.findByRole("option", { name: "billing" }));
    await user.click(screen.getByRole("button", { name: "Load messages" }));

    await waitFor(() =>
      expect(clients.pubsub.peekMessages).toHaveBeenCalledWith(expect.objectContaining({ subscriptionId: SUB_ID })),
    );
    expect(await screen.findByText(/Acknowledged up to sequence 5/)).toBeTruthy();
    expect(screen.getByText("No messages to show")).toBeTruthy();
  });

  it("shows a toast when messages cannot be loaded", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      peekMessages: vi.fn().mockRejectedValue(new ConnectError("boom", Code.Internal)),
    });
    renderPubSub(clients, TOPIC_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Load messages" }));

    expect(await within(document.body).findByText(/boom/)).toBeTruthy();
  });
});
