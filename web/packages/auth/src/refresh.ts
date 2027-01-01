export interface RefreshAccessTokenOptions {
  hydraPublicUrl: string;
  clientId: string;
  refreshToken: string;
}

/** Hydra answered and refused the refresh token: only a new login gets another one. */
export class RefreshRejectedError extends Error {}

export interface RefreshedTokens {
  accessToken: string;
  refreshToken: string;
  idToken: string;
  expiresAt: number; // Unix timestamp in seconds
}

interface HydraTokenResponse {
  access_token: string;
  refresh_token: string;
  id_token: string;
  expires_in: number;
}

/**
 * Exchanges a refresh token for a new access/refresh/id token triple via
 * Hydra's token endpoint (design doc 5.2). Mirrors callback.ts's
 * exchangeCodeForTokens but with the refresh_token grant instead of
 * authorization_code.
 */
export async function refreshAccessToken(options: RefreshAccessTokenOptions): Promise<RefreshedTokens> {
  const response = await fetch(`${options.hydraPublicUrl}/oauth2/token`, {
    method: "POST",
    headers: {
      "Content-Type": "application/x-www-form-urlencoded",
    },
    body: new URLSearchParams({
      grant_type: "refresh_token",
      refresh_token: options.refreshToken,
      client_id: options.clientId,
    }).toString(),
  });

  if (!response.ok) {
    const error = await response.text();
    const message = `Token refresh failed: ${response.status} ${error}`;
    // 400 is invalid_grant (RFC 6749 section 5.2). Anything else may pass on a retry.
    if (response.status === 400 || response.status === 401) throw new RefreshRejectedError(message);
    throw new Error(message);
  }

  const tokens: HydraTokenResponse = await response.json();
  const expiresAt = Math.floor(Date.now() / 1000) + tokens.expires_in;

  return {
    accessToken: tokens.access_token,
    refreshToken: tokens.refresh_token,
    idToken: tokens.id_token,
    expiresAt,
  };
}
