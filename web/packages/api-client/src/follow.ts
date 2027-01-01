import type { MessageInitShape } from "@bufbuild/protobuf";
import { type CallOptions, type Client, Code, ConnectError } from "@connectrpc/connect";
import type { BuildService, FollowBuildLogsRequestSchema } from "./gen/paas/build/v1/build_pb.js";
import type {
  GetWorkloadLogsRequestSchema,
  LogEntry,
  WorkloadObservabilityService,
} from "./gen/paas/workloadobs/v1/workloadobs_pb.js";

// A server ends a log stream with the access token that opened it (ADR-0139) and at its maximum
// duration, both as DeadlineExceeded. These readers open it again, yielding nothing twice.

const RETRY_DELAY_MS = 1000;
/** A stream that ends sooner than this with nothing new made no progress. */
const SHORT_STREAM_MS = 5000;
const MAX_STALLS = 3;
/** The limit is for the first read. A later one takes all that was written since; the server caps it. */
const NO_LIMIT = 2 ** 31 - 1;

async function* followAgain<T>(open: () => AsyncIterable<T>, signal?: AbortSignal): AsyncGenerator<T, void, undefined> {
  let stalls = 0;
  for (;;) {
    const started = Date.now();
    let received = false;
    try {
      for await (const item of open()) {
        received = true;
        yield item;
      }
      return;
    } catch (e) {
      if (signal?.aborted || ConnectError.from(e).code !== Code.DeadlineExceeded) throw e;
      if (received || Date.now() - started >= SHORT_STREAM_MS) stalls = 0;
      else if (++stalls >= MAX_STALLS) throw e;
    }
    await new Promise((resolve) => setTimeout(resolve, RETRY_DELAY_MS));
    signal?.throwIfAborted();
  }
}

/** The text of a Build's log as it is written. */
export function followBuildLogs(
  client: Client<typeof BuildService>,
  req: MessageInitShape<typeof FollowBuildLogsRequestSchema>,
  options?: CallOptions,
): AsyncGenerator<string, void, undefined> {
  let received = 0;
  return followAgain(async function* () {
    // Every stream starts at the beginning of the log.
    let skip = received;
    for await (const { content } of client.followBuildLogs(req, options)) {
      const seen = Math.min(skip, content.length);
      skip -= seen;
      if (seen > 0 && seen === content.length) continue;
      received += content.length - seen;
      yield content.slice(seen);
    }
  }, options?.signal);
}

/** How far behind the newest entry a cut follow reads again, for a line written earlier and
 * ingested later. It is the server's own lag window. */
const RESUME_OVERLAP_SECONDS = 30n;
/** The least number of remembered entries worth pruning. */
const PRUNE_POINT = 1024;

type Time = NonNullable<LogEntry["time"]>;

const keyOf = (e: LogEntry) => JSON.stringify([String(e.time?.seconds), e.time?.nanos, e.pod, e.container, e.message]);

const before = (a: Time, b: Time) => a.seconds < b.seconds || (a.seconds === b.seconds && a.nanos < b.nanos);

/** The entries within the overlap of the newest one: reading again from there gets them once more. */
class RecentEntries {
  private first?: Time;
  private newest?: Time;
  private kept: { time: Time; key: string }[] = [];
  private pruneAt = PRUNE_POINT;

  add(e: LogEntry): void {
    if (!e.time) return;
    this.first ??= e.time;
    if (!this.newest || before(this.newest, e.time)) this.newest = e.time;
    this.kept.push({ time: e.time, key: keyOf(e) });
    if (this.kept.length < this.pruneAt) return;
    this.prune();
    this.pruneAt = Math.max(2 * this.kept.length, PRUNE_POINT);
  }

  /** Where the next stream starts: not behind the first entry, so a first read cut at its limit
   * does not get older lines later. */
  start(): Time | undefined {
    if (!this.first || !this.newest) return undefined;
    const from = { ...this.newest, seconds: this.newest.seconds - RESUME_OVERLAP_SECONDS };
    return before(from, this.first) ? this.first : from;
  }

  private prune(): void {
    const from = this.start();
    if (from) this.kept = this.kept.filter((k) => !before(k.time, from));
  }

  /** Returns a test for entries the next stream repeats, each counted off once. */
  replayed(): (e: LogEntry) => boolean {
    this.prune();
    const remaining = new Map<string, number>();
    for (const { key } of this.kept) remaining.set(key, (remaining.get(key) ?? 0) + 1);
    return (e) => {
      const key = keyOf(e);
      const count = remaining.get(key);
      if (!count) return false;
      remaining.set(key, count - 1);
      return true;
    };
  }
}

/** GetWorkloadLogs; with `follow`, a stream the server ends is followed again from 30s before the newest entry. */
export function followWorkloadLogs(
  client: Client<typeof WorkloadObservabilityService>,
  req: MessageInitShape<typeof GetWorkloadLogsRequestSchema>,
  options?: CallOptions,
): AsyncIterable<LogEntry> {
  if (!req.follow) return client.getWorkloadLogs(req, options);
  const recent = new RecentEntries();
  let opened = false;
  return followAgain(async function* () {
    const replayed = recent.replayed();
    const next = opened ? ({ ...req, startTime: recent.start() ?? req.startTime, limit: NO_LIMIT } as typeof req) : req;
    opened = true;
    for await (const e of client.getWorkloadLogs(next, options)) {
      if (replayed(e)) continue;
      recent.add(e);
      yield e;
    }
  }, options?.signal);
}
