import { afterEach, describe, expect, test } from "vitest";
import { PubSubService } from "../gen/paas/pubsub/v1/pubsub_pb.js";
import { pubsubClient } from "./pubsub.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

async function setup(impl: Parameters<typeof serveForTest<typeof PubSubService>>[1]) {
  const { client, close } = await serveForTest(PubSubService, impl);
  closers.push(close);
  return pubsubClient(client);
}

describe("pubsubClient", () => {
  test("publishMessage sends data and headers and returns the sequence", async () => {
    // Arrange
    let seen: { data: Uint8Array; headers: Record<string, string> } | undefined;
    const ps = await setup({
      publishMessage(req) {
        seen = { data: req.data, headers: req.headers };
        return { sequence: 42n };
      },
    });

    // Act
    const seq = await ps.publishMessage({
      projectId: "p",
      topicId: "t",
      data: new Uint8Array([1, 2]),
      headers: { k: "v" },
    });

    // Assert
    expect(seq).toBe(42n);
    expect(Array.from(seen!.data)).toEqual([1, 2]);
    expect(seen!.headers).toEqual({ k: "v" });
  });

  test("listTopics and listSubscriptions follow pages", async () => {
    // Arrange
    const ps = await setup({
      listTopics: (req) =>
        req.pageToken
          ? { topics: [{ topicId: "t2" }], nextPageToken: "" }
          : { topics: [{ topicId: "t1" }], nextPageToken: "n" },
      listSubscriptions: () => ({ subscriptions: [{ subscriptionId: "s1" }], nextPageToken: "" }),
    });

    // Act
    const topics: string[] = [];
    for await (const t of ps.listTopics({ projectId: "p" })) topics.push(t.topicId);
    const subs: string[] = [];
    for await (const s of ps.listSubscriptions({ projectId: "p", topicId: "t1" })) subs.push(s.subscriptionId);

    // Assert
    expect(topics).toEqual(["t1", "t2"]);
    expect(subs).toEqual(["s1"]);
  });

  test("getLimits returns the bare limit list and revokeCredentials resolves void", async () => {
    // Arrange
    const ps = await setup({ getLimits: () => ({ limits: [{ resource: "topics" }] }), revokeCredentials: () => ({}) });

    // Act / Assert
    expect((await ps.getLimits({ projectId: "p" })).map((l) => l.resource)).toEqual(["topics"]);
    await expect(ps.revokeCredentials({ projectId: "p", userPublicKey: "k" })).resolves.toBeUndefined();
  });
});
