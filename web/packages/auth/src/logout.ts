import { type QueryClient } from "@tanstack/react-query";
import type { TokenStore } from "./token-store";

export interface HandleLogoutOptions {
  hydraPublicUrl: string;
  // Where Hydra sends the browser back to after RP-Initiated Logout
  // completes. Must exactly match one of the URIs registered as this
  // client's post_logout_redirect_uris (RegisterPublicClient) - Hydra
  // requires this param to actually redirect back to the app at all;
  // without it, it falls back to its own generic logout confirmation page
  // (confirmed against a real Hydra container).
  postLogoutRedirectUri: string;
  tokenStore: TokenStore;
  queryClient: QueryClient;
}

/**
 * Logs out the user by:
 * 1. Clearing in-memory tokens
 * 2. Clearing TanStack Query cache
 * 3. Revoking refresh token at Hydra
 * 4. Navigating to RP-Initiated Logout
 *
 * Per design doc 5.1: full logout requires both clearing browser state AND
 * Hydra session termination. Token revocation at Hydra prevents token reuse
 * if they were compromised.
 */
export async function handleLogout(options: HandleLogoutOptions): Promise<void> {
  // Get tokens before clearing (need ID token for logout endpoint)
  const idToken = options.tokenStore.getIdToken();
  const refreshToken = options.tokenStore.getRefreshToken();

  // 1. Clear in-memory tokens
  options.tokenStore.clear();

  // 2. Clear TanStack Query cache (prevents stale data leaking to next user)
  options.queryClient.clear();

  // 3. Revoke refresh token at Hydra (best-effort, don't fail logout if this fails)
  if (refreshToken) {
    try {
      await revokeRefreshToken({
        hydraPublicUrl: options.hydraPublicUrl,
        refreshToken,
      });
    } catch (error) {
      // Log but don't throw - revocation failure shouldn't block logout
      console.warn("Refresh token revocation failed:", error);
    }
  }

  // 4. Navigate to Hydra RP-Initiated Logout
  const logoutUrl = new URL(`${options.hydraPublicUrl}/oauth2/sessions/logout`);
  logoutUrl.searchParams.set("post_logout_redirect_uri", options.postLogoutRedirectUri);
  if (idToken) {
    logoutUrl.searchParams.set("id_token_hint", idToken);
  }
  window.location.assign(logoutUrl.toString());
}

async function revokeRefreshToken(options: { hydraPublicUrl: string; refreshToken: string }): Promise<void> {
  const response = await fetch(`${options.hydraPublicUrl}/oauth2/revoke`, {
    method: "POST",
    headers: {
      "Content-Type": "application/x-www-form-urlencoded",
    },
    body: new URLSearchParams({
      token: options.refreshToken,
    }).toString(),
  });

  if (!response.ok) {
    throw new Error(`Token revocation failed: ${response.status}`);
  }
}
