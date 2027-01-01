import { afterEach, describe, expect, test } from "vitest";
import { ResourcePhase } from "../gen/paas/common/v1/status_pb.js";
import { DatabaseService } from "../gen/paas/database/v1/database_pb.js";
import { databaseClient } from "./database.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

async function setup(impl: Parameters<typeof serveForTest<typeof DatabaseService>>[1]) {
  const { client, close } = await serveForTest(DatabaseService, impl);
  closers.push(close);
  return databaseClient(client);
}

describe("databaseClient", () => {
  test("waitDatabase polls until the phase settles", async () => {
    // Arrange
    let calls = 0;
    const db = await setup({
      getDatabase: () => ({
        databaseId: "d",
        status: { phase: ++calls < 3 ? ResourcePhase.IN_PROGRESS : ResourcePhase.AVAILABLE },
      }),
    });

    // Act
    const got = await db.waitDatabase({ databaseId: "d" }, { intervalMs: 1 });

    // Assert
    expect(got.status?.phase).toBe(ResourcePhase.AVAILABLE);
    expect(calls).toBe(3);
  });

  test("waitDatabase surfaces a get failure immediately", async () => {
    // Arrange
    const db = await setup({}); // unimplemented -> error

    // Act / Assert
    await expect(db.waitDatabase({ databaseId: "d" }, { intervalMs: 1 })).rejects.toMatchObject({ code: 12 });
  });

  test("listBackups and listDatabases follow pages", async () => {
    // Arrange
    const db = await setup({
      listBackups: (req) =>
        req.pageToken
          ? { backups: [{ backupId: "b2" }], nextPageToken: "" }
          : { backups: [{ backupId: "b1" }], nextPageToken: "x" },
      listDatabases: () => ({ databases: [{ databaseId: "d1" }], nextPageToken: "" }),
    });

    // Act
    const backups: string[] = [];
    for await (const b of db.listBackups({ databaseId: "d" })) backups.push(b.backupId);
    const dbs: string[] = [];
    for await (const d of db.listDatabases({})) dbs.push(d.databaseId);

    // Assert
    expect(backups).toEqual(["b1", "b2"]);
    expect(dbs).toEqual(["d1"]);
  });
});
