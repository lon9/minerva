import { handleLogin } from "./login";
import { type RefreshedTokens, RefreshRejectedError, refreshAccessToken } from "./refresh";
import type { TokenStore } from "./token-store";

export interface CreateTokenRefresherOptions {
  hydraPublicUrl: string;
  clientId: string;
  redirectUri: string;
  tokenStore: TokenStore;
}

/**
 * Builds the `refreshTokens` callback createAuthInterceptor calls on a 401
 * (design doc 5.2). On success, persists the new tokens into tokenStore so
 * the rest of the app (getAccessToken/getRefreshToken) sees them
 * immediately. When Hydra refuses the refresh token - it expired or was
 * revoked, distinct from the access token expiry this function exists to
 * fix - clears the store and redirects to Hydra login for the current
 * path (5章); if Hydra's own session is still alive this round-trips back
 * near-instantly, otherwise the user lands on the real login form. Any
 * other failure is only thrown: the next request tries again.
 */
export function createTokenRefresher(options: CreateTokenRefresherOptions): () => Promise<RefreshedTokens> {
  // Single-flight: Hydra rotates the refresh token, so a second call made with
  // the same one would be treated as reuse and revoke the whole family.
  let inFlight: Promise<RefreshedTokens> | null = null;
  const refresh = async (): Promise<RefreshedTokens> => {
    const refreshToken = options.tokenStore.getRefreshToken();
    if (!refreshToken) {
      return redirectToLogin(options);
    }

    try {
      const refreshed = await refreshAccessToken({
        hydraPublicUrl: options.hydraPublicUrl,
        clientId: options.clientId,
        refreshToken,
      });
      options.tokenStore.setTokens(refreshed);
      return refreshed;
    } catch (error) {
      // A passing failure must not take the page, and what is typed into it, away.
      if (!(error instanceof RefreshRejectedError)) throw error;
      return redirectToLogin(options);
    }
  };
  return () => {
    inFlight ??= refresh().finally(() => {
      inFlight = null;
    });
    return inFlight;
  };
}

async function redirectToLogin(options: CreateTokenRefresherOptions): Promise<never> {
  options.tokenStore.clear();
  await handleLogin({
    hydraPublicUrl: options.hydraPublicUrl,
    clientId: options.clientId,
    redirectUri: options.redirectUri,
    originalPath: `${window.location.pathname}${window.location.search}`,
  });
  // handleLogin performs a full-page navigation (window.location.assign);
  // this only throws to keep the caller from proceeding with no access
  // token in the (jsdom-only) gap before that navigation actually happens.
  throw new Error("Refresh token unavailable; redirecting to login");
}
