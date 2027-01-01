import { Code, ConnectError } from "@connectrpc/connect";

const RETRY_DELAY_MS = 1000;
/** A stream that ends sooner than this with nothing new made no progress. */
const SHORT_STREAM_MS = 5000;
const MAX_STALLS = 3;

/**
 * Reads `open()` and opens it again while the server ends the stream on purpose: with the access
 * token that opened it (ADR-0139) or at its maximum duration, both as DeadlineExceeded. `open`
 * yields only what has not been received yet.
 */
export async function* followAgain<T>(
  open: () => AsyncIterable<T>,
  signal?: AbortSignal,
): AsyncGenerator<T, void, undefined> {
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
