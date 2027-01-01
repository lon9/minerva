import { afterEach, describe, expect, test } from "vitest";
import { ResourcePhase } from "../gen/paas/common/v1/status_pb.js";
import { KVService } from "../gen/paas/kv/v1/kv_pb.js";
import { kvClient } from "./kv.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

async function setup(impl: Parameters<typeof serveForTest<typeof KVService>>[1]) {
  const { client, close } = await serveForTest(KVService, impl);
  closers.push(close);
  return kvClient(client);
}

describe("kvClient", () => {
  test("waitKVStore polls until the phase settles", async () => {
    // Arrange
    let calls = 0;
    const kv = await setup({
      getKVStore: () => ({
        kvStoreId: "k",
        status: { phase: ++calls < 3 ? ResourcePhase.IN_PROGRESS : ResourcePhase.AVAILABLE },
      }),
    });

    // Act
    const got = await kv.waitKVStore({ kvStoreId: "k" }, { intervalMs: 1 });

    // Assert
    expect(got.status?.phase).toBe(ResourcePhase.AVAILABLE);
    expect(calls).toBe(3);
  });

  test("waitKVStore surfaces a get failure immediately", async () => {
    // Arrange
    const kv = await setup({}); // unimplemented -> error

    // Act / Assert
    await expect(kv.waitKVStore({ kvStoreId: "k" }, { intervalMs: 1 })).rejects.toMatchObject({ code: 12 });
  });

  test("listKVStores follows pages", async () => {
    // Arrange
    const kv = await setup({
      listKVStores: (req) =>
        req.pageToken
          ? { kvStores: [{ kvStoreId: "k2" }], nextPageToken: "" }
          : { kvStores: [{ kvStoreId: "k1" }], nextPageToken: "x" },
    });

    // Act
    const ids: string[] = [];
    for await (const k of kv.listKVStores({})) ids.push(k.kvStoreId);

    // Assert
    expect(ids).toEqual(["k1", "k2"]);
  });
});
