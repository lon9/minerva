import { afterEach, describe, expect, test } from "vitest";
import { VolumeService } from "../gen/paas/application/v1/volume_pb.js";
import { ResourcePhase } from "../gen/paas/common/v1/status_pb.js";
import { DatabaseService } from "../gen/paas/database/v1/database_pb.js";
import { ProjectService } from "../gen/paas/project/v1/project_pb.js";
import { PubSubService } from "../gen/paas/pubsub/v1/pubsub_pb.js";
import { RoutingService } from "../gen/paas/routing/v1/routing_pb.js";
import { StorageService } from "../gen/paas/storage/v1/storage_pb.js";
import { applicationClient } from "./application.js";
import { databaseClient } from "./database.js";
import { projectClient } from "./project.js";
import { pubsubClient } from "./pubsub.js";
import { routingClient } from "./routing.js";
import { storageClient } from "./storage.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

describe("waits for a resource being created", () => {
  test.each([
    { phase: ResourcePhase.AVAILABLE, reason: "" },
    { phase: ResourcePhase.FAILED, reason: "Broken" },
    { phase: ResourcePhase.IN_PROGRESS, reason: "WaitingForFirstConsumer" },
  ])("waitVolume ends at %o", async (end) => {
    // Arrange
    let calls = 0;
    const { client, close } = await serveForTest(VolumeService, {
      getVolume: () => ({ status: ++calls < 2 ? { phase: ResourcePhase.IN_PROGRESS, reason: "Provisioning" } : end }),
    });
    closers.push(close);

    // Act
    const got = await applicationClient(client).waitVolume({}, { intervalMs: 1 });

    // Assert
    expect(got.status?.reason).toBe(end.reason);
    expect(calls).toBe(2);
  });

  test.each([
    { phase: ResourcePhase.AVAILABLE, reason: "" },
    { phase: ResourcePhase.FAILED, reason: "Broken" },
    { phase: ResourcePhase.IN_PROGRESS, reason: "AwaitingProvisioning" },
    { phase: ResourcePhase.IN_PROGRESS, reason: "NoWorkloadServiceEnabled" },
  ])("waitEnvironment ends at %o", async (end) => {
    // Arrange
    let calls = 0;
    const { client, close } = await serveForTest(ProjectService, {
      getEnvironment: () => ({
        status: ++calls < 2 ? { phase: ResourcePhase.IN_PROGRESS, reason: "Provisioning" } : end,
      }),
    });
    closers.push(close);

    // Act
    const got = await projectClient(client).waitEnvironment({}, { intervalMs: 1 });

    // Assert
    expect(got.status?.reason).toBe(end.reason);
    expect(calls).toBe(2);
  });

  test.each([
    { phase: ResourcePhase.AVAILABLE, reason: "" },
    { phase: ResourcePhase.FAILED, reason: "Broken" },
  ])("waitBucket ends at %o", async (end) => {
    // Arrange
    let calls = 0;
    const { client, close } = await serveForTest(StorageService, {
      getBucket: () => ({ status: ++calls < 2 ? { phase: ResourcePhase.IN_PROGRESS, reason: "Provisioning" } : end }),
    });
    closers.push(close);

    // Act
    const got = await storageClient(client).waitBucket({}, { intervalMs: 1 });

    // Assert
    expect(got.status?.reason).toBe(end.reason);
    expect(calls).toBe(2);
  });

  test.each([
    { phase: ResourcePhase.AVAILABLE, reason: "" },
    { phase: ResourcePhase.FAILED, reason: "Broken" },
  ])("waitTopic ends at %o", async (end) => {
    // Arrange
    let calls = 0;
    const { client, close } = await serveForTest(PubSubService, {
      getTopic: () => ({ status: ++calls < 2 ? { phase: ResourcePhase.IN_PROGRESS, reason: "Provisioning" } : end }),
    });
    closers.push(close);

    // Act
    const got = await pubsubClient(client).waitTopic({}, { intervalMs: 1 });

    // Assert
    expect(got.status?.reason).toBe(end.reason);
    expect(calls).toBe(2);
  });

  test.each([
    { phase: ResourcePhase.AVAILABLE, reason: "" },
    { phase: ResourcePhase.FAILED, reason: "Broken" },
  ])("waitSubscription ends at %o", async (end) => {
    // Arrange
    let calls = 0;
    const { client, close } = await serveForTest(PubSubService, {
      getSubscription: () => ({
        status: ++calls < 2 ? { phase: ResourcePhase.IN_PROGRESS, reason: "Provisioning" } : end,
      }),
    });
    closers.push(close);

    // Act
    const got = await pubsubClient(client).waitSubscription({}, { intervalMs: 1 });

    // Assert
    expect(got.status?.reason).toBe(end.reason);
    expect(calls).toBe(2);
  });

  test.each([
    { phase: ResourcePhase.AVAILABLE, reason: "" },
    { phase: ResourcePhase.FAILED, reason: "Broken" },
  ])("waitCustomDomain ends at %o", async (end) => {
    // Arrange
    let calls = 0;
    const { client, close } = await serveForTest(RoutingService, {
      getCustomDomain: () => ({
        status: ++calls < 2 ? { phase: ResourcePhase.IN_PROGRESS, reason: "Provisioning" } : end,
      }),
    });
    closers.push(close);

    // Act
    const got = await routingClient(client).waitCustomDomain({}, { intervalMs: 1 });

    // Assert
    expect(got.status?.reason).toBe(end.reason);
    expect(calls).toBe(2);
  });

  test("waitBackup finds the backup on a later page", async () => {
    // Arrange
    const { client, close } = await serveForTest(DatabaseService, {
      listBackups: (req) =>
        req.pageToken
          ? { backups: [{ backupId: "b1", status: { phase: ResourcePhase.AVAILABLE } }] }
          : { backups: [{ backupId: "other" }], nextPageToken: "t" },
    });
    closers.push(close);

    // Act
    const got = await databaseClient(client).waitBackup({ databaseId: "d" }, "b1", { intervalMs: 1 });

    // Assert
    expect(got.backupId).toBe("b1");
  });

  test("waitBackup fails when the backup is not listed", async () => {
    // Arrange
    const { client, close } = await serveForTest(DatabaseService, { listBackups: () => ({}) });
    closers.push(close);

    // Act / Assert
    await expect(
      databaseClient(client).waitBackup({ databaseId: "d" }, "gone", { intervalMs: 1 }),
    ).rejects.toMatchObject({
      code: 5,
    });
  });
});
