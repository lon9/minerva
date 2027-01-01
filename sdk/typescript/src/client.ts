import type { DescService } from "@bufbuild/protobuf";
import {
  Code,
  ConnectError,
  createClient as createConnectClient,
  type Interceptor,
  type Client as ServiceClient,
  type Transport,
} from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import { parseEndpoint } from "./endpoint.js";

/** Resolves a valid bearer access token on demand; called once per RPC (per stream open). */
export interface TokenSource {
  token(signal?: AbortSignal): Promise<string>;
}

export interface ClientOptions {
  /** Gateway endpoint: `https://host[:port]`, `http://host:port` or `host:port`. */
  endpoint: string;
  /** Fixed bearer token. Ignored when `tokenSource` is set. */
  token?: string;
  tokenSource?: TokenSource;
  /** Deadline for a unary call that has none. Default 30 s. Streams are never bounded. */
  callTimeoutMs?: number;
}

/** Deadline given to a unary call that has none (docs/design/sdk-common-behavior.md section 6). */
export const DEFAULT_CALL_TIMEOUT_MS = 30_000;

/** Entry point of the SDK: a Connect transport with bearer auth and a default deadline. */
export interface Client {
  readonly transport: Transport;
  /** Builds a typed client for a generated service descriptor. */
  service<T extends DescService>(service: T): ServiceClient<T>;
}

export function createClient(options: ClientOptions): Client {
  const { baseUrl, tls } = parseEndpoint(options.endpoint);
  const transport = createConnectTransport({
    baseUrl,
    httpVersion: tls ? "2" : "1.1",
    interceptors: [deadlineInterceptor(options.callTimeoutMs ?? DEFAULT_CALL_TIMEOUT_MS), bearerInterceptor(options)],
  });
  return { transport, service: (svc) => createConnectClient(svc, transport) };
}

function deadlineInterceptor(timeoutMs: number): Interceptor {
  return (next) => async (req) => {
    // A call given its own deadline (timeoutMs) carries it in this header and keeps it.
    if (req.stream || req.header.has("Connect-Timeout-Ms")) return next(req);
    const timeout = AbortSignal.timeout(timeoutMs);
    try {
      return await next({ ...req, signal: AbortSignal.any([req.signal, timeout]) });
    } catch (e) {
      // The abort surfaces as "canceled"; our own deadline is "deadline_exceeded".
      if (timeout.aborted && !req.signal.aborted)
        throw new ConnectError(`call exceeded ${timeoutMs}ms`, Code.DeadlineExceeded, undefined, undefined, e);
      throw e;
    }
  };
}

function bearerInterceptor({ token, tokenSource }: ClientOptions): Interceptor {
  return (next) => async (req) => {
    const resolved = tokenSource ? await resolveToken(tokenSource, req.signal) : token;
    if (resolved) req.header.set("Authorization", `Bearer ${resolved}`);
    return next(req);
  };
}

/**
 * A failure to resolve a token is reported as an RPC error rather than a transport one, so callers
 * treat it like the server refusing the credential (section 6): already-coded ConnectErrors
 * (e.g. unavailable) keep their code; anything else is unauthenticated.
 */
async function resolveToken(source: TokenSource, signal: AbortSignal): Promise<string> {
  try {
    return await source.token(signal);
  } catch (e) {
    if (signal.aborted)
      throw ConnectError.from(
        signal.reason ?? e,
        signal.reason?.name === "TimeoutError" ? Code.DeadlineExceeded : Code.Canceled,
      );
    if (e instanceof ConnectError)
      throw new ConnectError(`resolve credentials: ${e.rawMessage}`, e.code, undefined, undefined, e);
    throw new ConnectError(
      `resolve credentials: ${e instanceof Error ? e.message : String(e)}`,
      Code.Unauthenticated,
      undefined,
      undefined,
      e,
    );
  }
}
