import type { Client } from "../client.js";
import { followAgain } from "../follow.js";
import { type LogEntry, WorkloadObservabilityService } from "../gen/paas/workloadobs/v1/workloadobs_pb.js";
import type { In } from "./util.js";

/** The limit is for the first read. A later one takes all that was written since; the server caps it. */
const NO_LIMIT = 2 ** 31 - 1;

/** 1:1 wrapper over WorkloadObservabilityService. */
export function workloadobsClient(client: Client) {
  const svc = client.service(WorkloadObservabilityService);
  return {
    /**
     * Server stream of log entries; aborting `signal` or leaving the loop closes it. With `follow`,
     * a stream the server ends is followed again from 30s before the newest entry, yielding no entry twice.
     */
    getWorkloadLogs: (req: In<typeof svc.getWorkloadLogs>, signal?: AbortSignal): AsyncIterable<LogEntry> => {
      if (!req.follow) return svc.getWorkloadLogs(req, { signal });
      const recent = new RecentEntries();
      let opened = false;
      return followAgain(async function* () {
        const replayed = recent.replayed();
        const next = opened
          ? ({ ...req, startTime: recent.start() ?? req.startTime, limit: NO_LIMIT } as typeof req)
          : req;
        opened = true;
        for await (const entry of svc.getWorkloadLogs(next, { signal })) {
          if (replayed(entry)) continue;
          recent.add(entry);
          yield entry;
        }
      }, signal);
    },
    /** The matching log entries, oldest first. */
    queryWorkloadLogs: async (req: In<typeof svc.queryWorkloadLogs>) => (await svc.queryWorkloadLogs(req)).entries,
    getWorkloadMetrics: async (req: In<typeof svc.getWorkloadMetrics>) => (await svc.getWorkloadMetrics(req)).points,
  };
}

export type WorkloadobsClient = ReturnType<typeof workloadobsClient>;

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
