import { afterEach, describe, expect, test } from "vitest";
import { ConfigService } from "../gen/paas/config/v1/config_pb.js";
import { configClient } from "./config.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

describe("configClient", () => {
  test("listConfigRevisions follows pages and deleteConfigRevision resolves to undefined", async () => {
    // Arrange
    const { client, close } = await serveForTest(ConfigService, {
      listConfigRevisions: (req) =>
        req.pageToken
          ? { configRevisions: [{ name: "app-2" }], nextPageToken: "" }
          : { configRevisions: [{ name: "app-1" }], nextPageToken: "n" },
      deleteConfigRevision: () => ({}),
      getConfigRevision: (req) => ({ name: req.configRevisionName }),
      createConfigRevision: () => ({ name: "app-3" }),
    });
    closers.push(close);
    const c = configClient(client);

    // Act
    const names: string[] = [];
    for await (const r of c.listConfigRevisions({ projectId: "p", environmentId: "e" })) names.push(r.name);
    const got = await c.getConfigRevision({ projectId: "p", environmentId: "e", configRevisionName: "app-1" });
    const created = await c.createConfigRevision({ projectId: "p", environmentId: "e" });
    const deleted = await c.deleteConfigRevision({ projectId: "p", environmentId: "e", configRevisionName: "app-1" });

    // Assert
    expect(names).toEqual(["app-1", "app-2"]);
    expect(got.name).toBe("app-1");
    expect(created.name).toBe("app-3");
    expect(deleted).toBeUndefined();
  });
});
