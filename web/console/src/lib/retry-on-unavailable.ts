import { Code, ConnectError } from "@connectrpc/connect";

interface RetryOptions {
  /** Total number of calls, including the first (>= 1). */
  attempts: number;
  delayMs: number;
}

/**
 * Retries `fn` while the server answers UNAVAILABLE. CreateApplication returns
 * it until the Orchestrator has created the Environment's Namespace
 * (application-execution-design.md 4 章). Any other error is thrown at once;
 * after the last attempt the final UNAVAILABLE error is thrown.
 */
export async function retryOnUnavailable<T>(fn: () => Promise<T>, { attempts, delayMs }: RetryOptions): Promise<T> {
  for (let attempt = 1; ; attempt++) {
    try {
      return await fn();
    } catch (error) {
      const retryable = error instanceof ConnectError && error.code === Code.Unavailable;
      if (!retryable || attempt >= attempts) {
        throw error;
      }
      await new Promise((resolve) => setTimeout(resolve, delayMs));
    }
  }
}
