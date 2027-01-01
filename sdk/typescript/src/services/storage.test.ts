import { afterEach, describe, expect, test } from "vitest";
import { StorageService } from "../gen/paas/storage/v1/storage_pb.js";
import { storageClient } from "./storage.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

async function setup(impl: Parameters<typeof serveForTest<typeof StorageService>>[1]) {
  const { client, close } = await serveForTest(StorageService, impl);
  closers.push(close);
  return storageClient(client);
}

describe("storageClient", () => {
  test("listBuckets follows pages", async () => {
    // Arrange
    const st = await setup({
      listBuckets: (req) =>
        req.pageToken
          ? { buckets: [{ name: "b" }], nextPageToken: "" }
          : { buckets: [{ name: "a" }], nextPageToken: "n" },
    });

    // Act
    const names: string[] = [];
    for await (const b of st.listBuckets({ projectId: "p" })) names.push(b.name);

    // Assert
    expect(names).toEqual(["a", "b"]);
  });

  test("getStorageCredentials passes the bucket and accesses through", async () => {
    // Arrange
    let seen = "";
    const st = await setup({
      getStorageCredentials(req) {
        seen = `${req.bucketName}:${req.accesses.length}`;
        return {};
      },
    });

    // Act
    await st.getStorageCredentials({ projectId: "p", bucketName: "bk", accesses: [1, 2] });

    // Assert
    expect(seen).toBe("bk:2");
  });

  test("putObject returns the written object and getObject the content", async () => {
    // Arrange
    const st = await setup({
      putObject: (req) => ({ object: { key: req.key } }),
      getObject: () => ({ content: { case: "text", value: "saved" } }),
    });

    // Act
    const object = await st.putObject({
      projectId: "p",
      bucketName: "bk",
      key: "k",
      content: { case: "text", value: "saved" },
    });
    const got = await st.getObject({ projectId: "p", bucketName: "bk", key: "k" });

    // Assert
    expect(object?.key).toBe("k");
    expect(got.content).toEqual({ case: "text", value: "saved" });
  });

  test("listObjects follows every page", async () => {
    // Arrange
    const st = await setup({
      listObjects: (req) =>
        req.pageToken === "" ? { objects: [{ key: "a" }], nextPageToken: "t" } : { objects: [{ key: "b" }] },
    });

    // Act
    const keys: string[] = [];
    for await (const o of st.listObjects({ projectId: "p", bucketName: "bk" })) keys.push(o.key);

    // Assert
    expect(keys).toEqual(["a", "b"]);
  });

  test("getLimits returns the bare limit list", async () => {
    // Arrange
    const st = await setup({ getLimits: () => ({ limits: [{ resource: "buckets" }] }) });

    // Act / Assert
    expect((await st.getLimits({ projectId: "p" })).map((l) => l.resource)).toEqual(["buckets"]);
  });
});
