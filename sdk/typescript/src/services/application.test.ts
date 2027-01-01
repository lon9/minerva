import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, describe, expect, test } from "vitest";
import { ApplicationService } from "../gen/paas/application/v1/application_pb.js";
import { applicationClient } from "./application.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

async function setup(impl: Parameters<typeof serveForTest<typeof ApplicationService>>[1]) {
  const { client, close } = await serveForTest(ApplicationService, impl);
  closers.push(close);
  return applicationClient(client, { createRetry: { attempts: 3, backoffMs: 1 } });
}

describe("applicationClient", () => {
  test("listApplications follows next_page_token across pages", async () => {
    // Arrange
    const tokens: string[] = [];
    const app = await setup({
      listApplications(req) {
        tokens.push(req.pageToken);
        return req.pageToken === ""
          ? { applications: [{ applicationId: "a" }], nextPageToken: "p2" }
          : { applications: [{ applicationId: "b" }], nextPageToken: "" };
      },
    });

    // Act
    const ids: string[] = [];
    for await (const a of app.listApplications({ projectId: "p", environmentId: "e" })) ids.push(a.applicationId);

    // Assert
    expect(ids).toEqual(["a", "b"]);
    expect(tokens).toEqual(["", "p2"]);
  });

  test("createApplication retries UNAVAILABLE and then succeeds", async () => {
    // Arrange
    let calls = 0;
    const app = await setup({
      createApplication() {
        if (++calls < 3) throw new ConnectError("namespace not ready", Code.Unavailable);
        return { applicationId: "new" };
      },
    });

    // Act
    const got = await app.createApplication({ projectId: "p", environmentId: "e" });

    // Assert
    expect(got.applicationId).toBe("new");
    expect(calls).toBe(3);
  });

  test("createApplication gives up after the configured attempts with the last error", async () => {
    // Arrange
    let calls = 0;
    const app = await setup({
      createApplication() {
        calls++;
        throw new ConnectError("still not ready", Code.Unavailable);
      },
    });

    // Act / Assert
    await expect(app.createApplication({})).rejects.toMatchObject({ code: Code.Unavailable });
    expect(calls).toBe(3);
  });

  test("createApplication does not retry other errors", async () => {
    // Arrange
    let calls = 0;
    const app = await setup({
      createApplication() {
        calls++;
        throw new ConnectError("bad", Code.InvalidArgument);
      },
    });

    // Act / Assert
    await expect(app.createApplication({})).rejects.toMatchObject({ code: Code.InvalidArgument });
    expect(calls).toBe(1);
  });

  test("setAutoActivate and getAutoActivate return the bare boolean", async () => {
    // Arrange
    const app = await setup({
      setAutoActivate: (req) => ({ autoActivate: req.autoActivate }),
      getAutoActivate: () => ({ autoActivate: true }),
    });

    // Act / Assert
    expect(await app.setAutoActivate({ autoActivate: true })).toBe(true);
    expect(await app.getAutoActivate({})).toBe(true);
  });
});
