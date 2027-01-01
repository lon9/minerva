import { Code, ConnectError } from "@connectrpc/connect";
import { ResourcePhase, type ResourceStatus } from "./gen/paas/common/v1/status_pb.js";
import { isBlocked } from "./status.js";

/** Interval used when none (or a non-positive one) is given. */
export const DEFAULT_POLL_INTERVAL_MS = 2000;

export interface PollOptions {
  intervalMs?: number;
  /** Aborting ends the wait; the abort reason becomes the rejection. */
  signal?: AbortSignal;
}

/**
 * Calls `get` until `done` accepts its value (docs/design/sdk-common-behavior.md section 8).
 * A `get` that fails with `Unavailable` or `DeadlineExceeded` is read again until the signal aborts
 * (so without a signal an outage of any length is waited out). Any other failure rejects immediately;
 * an aborted signal rejects with its reason.
 */
export async function pollUntil<T>(
  get: (signal?: AbortSignal) => Promise<T>,
  done: (value: T) => boolean,
  options: PollOptions = {},
): Promise<T> {
  const { signal } = options;
  const intervalMs =
    options.intervalMs !== undefined && options.intervalMs > 0 ? options.intervalMs : DEFAULT_POLL_INTERVAL_MS;
  for (;;) {
    signal?.throwIfAborted();
    try {
      const value = await get(signal);
      if (done(value)) return value;
    } catch (err) {
      signal?.throwIfAborted();
      if (!isTransient(err)) throw err;
    }
    await sleep(intervalMs, signal);
  }
}

/**
 * Waits for a deletion: resolves once `get` answers NOT_FOUND or a DELETED status, and rejects when
 * the deletion is blocked on a person. Any other failure, PERMISSION_DENIED included, rejects as is.
 */
export async function pollUntilGone(
  get: (signal?: AbortSignal) => Promise<{ status?: Pick<ResourceStatus, "phase" | "reason"> }>,
  options: PollOptions = {},
): Promise<void> {
  const last = await pollUntil(
    async (signal) => {
      try {
        return (await get(signal)).status;
      } catch (err) {
        if (ConnectError.from(err).code !== Code.NotFound) throw err;
        return { phase: ResourcePhase.DELETED, reason: "" };
      }
    },
    (s) => s?.phase === ResourcePhase.DELETED || isBlocked(s),
    options,
  );
  if (isBlocked(last)) {
    throw new ConnectError(`the deletion is blocked (${last?.reason})`, Code.FailedPrecondition);
  }
}

/** A rate limit is not transient: waiting on would spend more of it. */
function isTransient(err: unknown): boolean {
  return err instanceof ConnectError && (err.code === Code.Unavailable || err.code === Code.DeadlineExceeded);
}

function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(signal.reason);
    const onAbort = () => {
      clearTimeout(timer);
      reject(signal?.reason);
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}
