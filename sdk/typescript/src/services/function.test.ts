import { afterEach, describe, expect, test } from "vitest";
import { ResourcePhase } from "../gen/paas/common/v1/status_pb.js";
import { FunctionService } from "../gen/paas/function/v1/function_pb.js";
import { functionClient } from "./function.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

async function setup(impl: Parameters<typeof serveForTest<typeof FunctionService>>[1]) {
  const { client, close } = await serveForTest(FunctionService, impl);
  closers.push(close);
  return functionClient(client);
}

describe("functionClient", () => {
  test("listFunctionVersions follows pages", async () => {
    // Arrange
    const fn = await setup({
      listFunctionVersions: (req) =>
        req.pageToken === ""
          ? { versions: [{ functionVersionId: "v1" }], nextPageToken: "n" }
          : { versions: [{ functionVersionId: "v2" }], nextPageToken: "" },
    });

    // Act
    const ids: string[] = [];
    for await (const v of fn.listFunctionVersions({ functionId: "f" })) ids.push(v.functionVersionId);

    // Assert
    expect(ids).toEqual(["v1", "v2"]);
  });

  test("waitFunctionVersion waits for the build's version to appear and settle", async () => {
    // Arrange
    let calls = 0;
    const fn = await setup({
      listFunctionVersions() {
        calls++;
        if (calls === 1) return { versions: [], nextPageToken: "" };
        const phase = calls === 2 ? ResourcePhase.IN_PROGRESS : ResourcePhase.AVAILABLE;
        return {
          versions: [
            { functionVersionId: "other", buildId: "b0", status: { phase: ResourcePhase.AVAILABLE } },
            { functionVersionId: "mine", buildId: "b1", status: { phase } },
          ],
          nextPageToken: "",
        };
      },
    });

    // Act
    const v = await fn.waitFunctionVersion({ functionId: "f" }, "b1", { intervalMs: 1 });

    // Assert
    expect(v?.functionVersionId).toBe("mine");
    expect(calls).toBe(3);
  });

  test("waitFunctionVersion rejects with the abort reason when cancelled", async () => {
    // Arrange
    const fn = await setup({ listFunctionVersions: () => ({ versions: [], nextPageToken: "" }) });
    const ac = new AbortController();
    setTimeout(() => ac.abort(new Error("stop")), 20);

    // Act / Assert
    await expect(
      fn.waitFunctionVersion({ functionId: "f" }, "b", { intervalMs: 5, signal: ac.signal }),
    ).rejects.toThrow("stop");
  });

  test("deleteFunction resolves without a value", async () => {
    // Arrange
    const fn = await setup({ deleteFunction: () => ({}) });

    // Act / Assert
    await expect(fn.deleteFunction({ functionId: "f" })).resolves.toBeUndefined();
  });
});
