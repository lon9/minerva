import { Code, ConnectError, type Interceptor } from "@connectrpc/connect";

export interface AuthInterceptorOptions {
  getAccessToken: () => string | null;
  getRefreshToken: () => string | null;
  getExpiresAt: () => number | null;
  refreshTokens: () => Promise<{
    accessToken: string;
    refreshToken: string;
    idToken: string;
    expiresAt: number;
  }>;
}

// How far ahead of the access token's `exp` (design doc 5.2) to trigger the
// proactive refresh. Generous relative to typical request latency, small
// relative to the 10-minute access token TTL (deploy/dev/compose/hydra/hydra.yml).
const PROACTIVE_REFRESH_BUFFER_SECONDS = 30;

function isExpiringSoon(expiresAt: number | null): boolean {
  if (expiresAt === null) {
    return false;
  }
  const nowSeconds = Math.floor(Date.now() / 1000);
  return expiresAt - nowSeconds <= PROACTIVE_REFRESH_BUFFER_SECONDS;
}

/**
 * Creates a Connect interceptor that injects Authorization header with Bearer token.
 * Per design doc 5.2, the primary refresh trigger is proactive: if the access
 * token's `exp` is near, it's refreshed before the request is sent. The
 * unauthenticated-response retry below is the fallback for whatever the
 * proactive check misses (clock skew, a token minted with unusually short TTL).
 * Single-flight refresh prevents concurrent token refresh requests either way.
 * Per ADR-0015: tokens are memory-only, never persisted.
 */
export function createAuthInterceptor(options: AuthInterceptorOptions): Interceptor {
  // Single-flight: concurrent 401s (e.g. several RPCs firing in parallel on
  // initial screen load) await the same in-progress refresh instead of each
  // triggering their own - Hydra's refresh token rotation would otherwise
  // treat the extra calls as reuse and revoke the whole token family.
  let inFlightRefresh: ReturnType<AuthInterceptorOptions["refreshTokens"]> | null = null;

  function refreshOnce(): ReturnType<AuthInterceptorOptions["refreshTokens"]> {
    if (!inFlightRefresh) {
      inFlightRefresh = options.refreshTokens().finally(() => {
        inFlightRefresh = null;
      });
    }
    return inFlightRefresh;
  }

  return (next) => async (req) => {
    let accessToken = options.getAccessToken();

    if (accessToken && options.getRefreshToken() && isExpiringSoon(options.getExpiresAt())) {
      const refreshed = await refreshOnce();
      accessToken = refreshed.accessToken;
    }

    if (accessToken) {
      req.header.set("Authorization", `Bearer ${accessToken}`);
    }

    try {
      return await next(req);
    } catch (error) {
      // Fallback retry (design doc 5.2): only for unauthenticated, and only
      // once per request - if the retried call is unauthenticated again,
      // that error propagates as-is rather than looping.
      if (!(error instanceof ConnectError) || error.code !== Code.Unauthenticated) {
        throw error;
      }
      if (!options.getRefreshToken()) {
        throw error;
      }

      const refreshed = await refreshOnce();
      req.header.set("Authorization", `Bearer ${refreshed.accessToken}`);
      return next(req);
    }
  };
}
