import { Code, ConnectError } from "@connectrpc/connect";

const MAX_RETRIES = 2;

/** Codes a retry can plausibly change: the backend or the network was briefly unreachable. */
const TRANSIENT_CODES: ReadonlySet<Code> = new Set([Code.Unavailable, Code.DeadlineExceeded, Code.Unknown]);

/**
 * React Query `retry` policy. A refusal (permission denied, not found, invalid
 * argument, failed precondition) gives the same answer again, so retrying it
 * only keeps the loading state on screen for seconds before the real reason
 * is shown. Only transient failures are retried, and only a few times.
 */
export function shouldRetryQuery(failureCount: number, error: unknown): boolean {
  if (failureCount >= MAX_RETRIES) return false;
  if (error instanceof ConnectError) return TRANSIENT_CODES.has(error.code);
  return true;
}
