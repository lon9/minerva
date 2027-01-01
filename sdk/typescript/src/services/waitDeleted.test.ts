import type { DescService } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, describe, expect, test } from "vitest";
import { VolumeService } from "../gen/paas/application/v1/volume_pb.js";
import { ResourcePhase } from "../gen/paas/common/v1/status_pb.js";
import { DatabaseService } from "../gen/paas/database/v1/database_pb.js";
import { KVService } from "../gen/paas/kv/v1/kv_pb.js";
import { PubSubService } from "../gen/paas/pubsub/v1/pubsub_pb.js";
import { applicationClient } from "./application.js";
import { databaseClient } from "./database.js";
import { kvClient } from "./kv.js";
import { pubsubClient } from "./pubsub.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

const gone = () => {
  throw new ConnectError("gone", Code.NotFound);
};

async function serve<T extends DescService>(service: T, impl: Parameters<typeof serveForTest<T>>[1]) {
  const { client, close } = await serveForTest(service, impl);
  closers.push(close);
  return client;
}

describe("waits for a resource being deleted", () => {
  test.each([
    [
      "waitVolumeDeleted",
      async () => applicationClient(await serve(VolumeService, { getVolume: gone })).waitVolumeDeleted({}),
    ],
    [
      "waitDatabaseDeleted",
      async () => databaseClient(await serve(DatabaseService, { getDatabase: gone })).waitDatabaseDeleted({}),
    ],
    ["waitKVStoreDeleted", async () => kvClient(await serve(KVService, { getKVStore: gone })).waitKVStoreDeleted({})],
    ["waitTopicDeleted", async () => pubsubClient(await serve(PubSubService, { getTopic: gone })).waitTopicDeleted({})],
    [
      "waitSubscriptionDeleted",
      async () => pubsubClient(await serve(PubSubService, { getSubscription: gone })).waitSubscriptionDeleted({}),
    ],
  ])("%s resolves once it is not found", async (_name, wait) => {
    await expect(wait()).resolves.toBeUndefined();
  });

  test("fails when the deletion is blocked", async () => {
    // Arrange
    const client = await serve(PubSubService, {
      getTopic: () => ({ status: { phase: ResourcePhase.DELETING, reason: "DeletionBlocked" } }),
    });

    // Act / Assert
    await expect(pubsubClient(client).waitTopicDeleted({})).rejects.toThrow("DeletionBlocked");
  });

  test("does not take a permission error for success", async () => {
    // Arrange
    const client = await serve(PubSubService, {
      getTopic: () => {
        throw new ConnectError("no", Code.PermissionDenied);
      },
    });

    // Act / Assert
    await expect(pubsubClient(client).waitTopicDeleted({})).rejects.toMatchObject({ code: Code.PermissionDenied });
  });
});
