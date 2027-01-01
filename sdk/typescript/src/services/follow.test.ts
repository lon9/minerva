import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, describe, expect, test } from "vitest";
import { BuildService } from "../gen/paas/build/v1/build_pb.js";
import { WorkloadObservabilityService } from "../gen/paas/workloadobs/v1/workloadobs_pb.js";
import { buildClient } from "./build.js";
import { serveForTest } from "./testserver.js";
import { workloadobsClient } from "./workloadobs.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

async function serve<T extends Parameters<typeof serveForTest>[0]>(
  service: T,
  impl: Parameters<typeof serveForTest<T>>[1],
) {
  const { client, close } = await serveForTest(service, impl);
  closers.push(close);
  return client;
}

const cut = () => new ConnectError("follow again", Code.DeadlineExceeded);
const ids = { projectId: "p", environmentId: "e", buildId: "b" };
const at = (seconds: number, message: string) => ({ time: { seconds: BigInt(seconds) }, pod: "p", message });

describe("a follow the server ends", () => {
  test("a build log resumes without repeating what was received", async () => {
    let streams = 0;
    const b = buildClient(
      await serve(BuildService, {
        async *followBuildLogs() {
          if (++streams === 1) {
            yield { content: "one\n" };
            throw cut();
          }
          yield { content: "one\ntwo\n" };
        },
      }),
    );

    let got = "";
    for await (const piece of b.followBuildLogs(ids)) got += piece;

    expect(got).toBe("one\ntwo\n");
    expect(streams).toBe(2);
  });

  test("gives up when streams keep ending with nothing new", async () => {
    let streams = 0;
    const b = buildClient(
      await serve(BuildService, {
        // biome-ignore lint/correctness/useYield: a stream that is cut before it sends anything
        async *followBuildLogs() {
          streams++;
          throw cut();
        },
      }),
    );

    const err = await (async () => {
      for await (const _ of b.followBuildLogs(ids));
    })().catch((e) => e);

    expect(err.code).toBe(Code.DeadlineExceeded);
    expect(streams).toBe(3);
  }, 10_000);

  test("workload logs read the last seconds again and repeat nothing", async () => {
    const starts: bigint[] = [];
    const limits: number[] = [];
    let streams = 0;
    const w = workloadobsClient(
      await serve(WorkloadObservabilityService, {
        async *getWorkloadLogs(req) {
          if (req.startTime) starts.push(req.startTime.seconds);
          limits.push(req.limit);
          if (++streams === 1) {
            yield at(100, "a");
            yield at(120, "x");
            yield at(140, "b");
            throw cut();
          }
          yield at(120, "x");
          // Written before "b" and ingested after it.
          yield at(130, "late");
          yield at(140, "b");
          yield at(140, "same time, new");
          yield at(141, "c");
        },
      }),
    );

    const got: string[] = [];
    for await (const e of w.getWorkloadLogs({ projectId: "p", follow: true, limit: 10 })) got.push(e.message);

    expect(got).toEqual(["a", "x", "b", "late", "same time, new", "c"]);
    expect(starts).toEqual([110n]);
    expect(limits).toEqual([10, 2 ** 31 - 1]);
  });

  test("workload logs are not read behind the first entry received", async () => {
    const starts: bigint[] = [];
    let streams = 0;
    const w = workloadobsClient(
      await serve(WorkloadObservabilityService, {
        async *getWorkloadLogs(req) {
          if (req.startTime) starts.push(req.startTime.seconds);
          yield at(100, "a");
          if (++streams === 1) throw cut();
        },
      }),
    );

    const got: string[] = [];
    for await (const e of w.getWorkloadLogs({ projectId: "p", follow: true, limit: 1 })) got.push(e.message);

    expect(got).toEqual(["a"]);
    expect(starts).toEqual([100n]);
  });
});
