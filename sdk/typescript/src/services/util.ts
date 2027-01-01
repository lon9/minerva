import type { DescMessage, MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { type Page, paginate } from "../paging.js";

/** A List request without the paging cursor, which the SDK manages. */
export type ListInit<S extends DescMessage> = Omit<MessageInitShape<S>, "pageToken">;

/** Lazily iterates a `page_token` List RPC (section 7), passing the cursor into the request. */
export function listAll<Req extends { pageToken?: string }, Item>(
  req: Omit<Req, "pageToken">,
  fetch: (req: Req) => Promise<{ items: readonly Item[]; nextPageToken: string }>,
): AsyncGenerator<Item, void, undefined> {
  return paginate<Item>(async (pageToken): Promise<Page<Item>> => fetch({ ...req, pageToken } as unknown as Req));
}

export interface RetryOptions {
  /** Total attempts including the first (>= 1). */
  attempts: number;
  backoffMs: number;
}

/**
 * Re-runs `call` while the server answers UNAVAILABLE, up to `attempts` times, then rethrows the
 * last error. Used by Create RPCs whose Environment Namespace may not exist yet.
 */
export async function retryUnavailable<T>(call: () => Promise<T>, { attempts, backoffMs }: RetryOptions): Promise<T> {
  const total = Math.max(attempts, 1);
  for (let attempt = 1; ; attempt++) {
    try {
      return await call();
    } catch (e) {
      if (attempt >= total || ConnectError.from(e).code !== Code.Unavailable) throw e;
    }
    await new Promise((r) => setTimeout(r, backoffMs));
  }
}

/** The request-init type of a generated client method (`client.service(X).method`). */
export type In<F extends (...args: never[]) => unknown> = Parameters<F>[0];
