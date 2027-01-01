import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { followBuildLogs, followWorkloadLogs } from "./follow.js";

const cut = () => new ConnectError("follow again", Code.DeadlineExceeded);

/** A stream per call, each yielding its script and throwing where the script has an error. */
function scripted<T>(...scripts: (T | Error)[][]) {
  const requests: unknown[] = [];
  const call = (req: unknown) => {
    requests.push(req);
    const script = scripts[Math.min(requests.length, scripts.length) - 1];
    return (async function* () {
      for (const item of script) {
        if (item instanceof Error) throw item;
        yield item;
      }
    })();
  };
  return { call, requests };
}

async function drain<T>(stream: AsyncIterable<T>): Promise<T[]> {
  const out: T[] = [];
  const reading = (async () => {
    for await (const item of stream) out.push(item);
  })();
  const settled = reading.then(
    () => undefined,
    (e: unknown) => e,
  );
  await vi.runAllTimersAsync();
  const error = await settled;
  if (error) throw error;
  return out;
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

const entry = (seconds: number, message: string) => ({
  time: { seconds: BigInt(seconds), nanos: 0 },
  pod: "p",
  container: "c",
  message,
});

describe("a follow the server ends", () => {
  test("a build log resumes without repeating what was received", async () => {
    const s = scripted([{ content: "one\n" }, cut()], [{ content: "one\ntwo\n" }]);

    const got = await drain(followBuildLogs({ followBuildLogs: s.call } as never, {}));

    expect(got.join("")).toBe("one\ntwo\n");
    expect(s.requests).toHaveLength(2);
  });

  test("gives up when streams keep ending with nothing new", async () => {
    const s = scripted<{ content: string }>([cut()]);

    await expect(drain(followBuildLogs({ followBuildLogs: s.call } as never, {}))).rejects.toThrow("follow again");

    expect(s.requests).toHaveLength(3);
  });

  test("workload logs read the last seconds again and repeat nothing", async () => {
    const s = scripted(
      [entry(100, "a"), entry(120, "x"), entry(140, "b"), cut()],
      // "late" was written before "b" and ingested after it.
      [entry(120, "x"), entry(130, "late"), entry(140, "b"), entry(140, "same time, new"), entry(141, "c")],
    );

    const got = await drain(followWorkloadLogs({ getWorkloadLogs: s.call } as never, { follow: true, limit: 10 }));

    expect(got.map((e) => e.message)).toEqual(["a", "x", "b", "late", "same time, new", "c"]);
    expect(s.requests[0]).toMatchObject({ limit: 10 });
    // The lines written between the two streams are not cut to the first read's limit.
    expect(s.requests[1]).toMatchObject({ startTime: { seconds: 110n }, limit: 2 ** 31 - 1 });
  });

  test("workload logs are not read behind the first entry received", async () => {
    const s = scripted([entry(100, "a"), cut()], [entry(100, "a")]);

    const got = await drain(followWorkloadLogs({ getWorkloadLogs: s.call } as never, { follow: true, limit: 1 }));

    expect(got.map((e) => e.message)).toEqual(["a"]);
    expect(s.requests[1]).toMatchObject({ startTime: { seconds: 100n } });
  });

  test("a read that does not follow is not reopened", async () => {
    const s = scripted([entry(1, "a"), cut()]);

    await expect(drain(followWorkloadLogs({ getWorkloadLogs: s.call } as never, { follow: false }))).rejects.toThrow();

    expect(s.requests).toHaveLength(1);
  });
});
