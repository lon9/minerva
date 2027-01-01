import { createRemoteJWKSet, jwtVerify } from "jose";
import type { TokenStore } from "./token-store";
import type { CurrentUser } from "./types";
import { readAndClearAuthFlowState, validateSameOriginPath } from "./utils";

export interface HandleCallbackOptions {
  hydraPublicUrl: string;
  // The `iss` the ID token must carry. Empty/unset means hydraPublicUrl; set it
  // when Hydra's configured issuer is not the URL the browser reaches Hydra at
  // (e.g. a cluster-internal https issuer behind a port-forward).
  hydraIssuer?: string;
  clientId: string;
  // Must exactly match the redirect_uri sent in the authorize request
  // (login.ts's handleLogin) - RFC 6749 4.1.3 requires echoing it back in
  // the token request when it was present in the authorize request, and
  // Hydra enforces an exact match (rejects a mismatch, including a missing
  // value, with invalid_grant).
  redirectUri: string;
  tokenStore: TokenStore;
}

export interface HandleCallbackResult {
  redirectPath: string;
  currentUser: CurrentUser;
}

interface HydraTokenResponse {
  access_token: string;
  refresh_token: string;
  id_token: string;
  expires_in: number;
  token_type?: string;
}

interface IDTokenClaims {
  iss: string;
  aud: string;
  exp: number;
  nonce: string;
  sub: string;
  [key: string]: unknown;
}

/**
 * Handles OAuth2 callback from Hydra.
 * Validates state, exchanges code for tokens, verifies ID token signature,
 * stores tokens, and redirects to original path.
 * Per design doc 5 step 4.
 */
export async function handleCallback(options: HandleCallbackOptions): Promise<HandleCallbackResult> {
  // Parse URL parameters
  const params = new URLSearchParams(window.location.search);
  const code = params.get("code");
  const state = params.get("state");
  const error = params.get("error");

  // Check for OAuth2 error response from Hydra
  if (error) {
    throw new Error(`OAuth2 error from Hydra: ${error}`);
  }

  if (!code) {
    throw new Error("Authorization code missing from callback");
  }

  if (!state) {
    throw new Error("State parameter missing");
  }

  // Read and verify flow state from sessionStorage
  const flowState = readAndClearAuthFlowState();
  if (!flowState) {
    throw new Error("Auth flow state not found in sessionStorage");
  }

  if (state !== flowState.state) {
    throw new Error("State mismatch");
  }

  // Exchange code for tokens
  const tokens = await exchangeCodeForTokens({
    hydraPublicUrl: options.hydraPublicUrl,
    code,
    codeVerifier: flowState.codeVerifier,
    clientId: options.clientId,
    redirectUri: options.redirectUri,
  });

  // Verify ID token (signature, iss, aud, exp, nonce)
  const claims = await verifyIdToken({
    idToken: tokens.id_token,
    hydraPublicUrl: options.hydraPublicUrl,
    hydraIssuer: options.hydraIssuer,
    clientId: options.clientId,
    nonce: flowState.nonce,
  });

  // Calculate expiration timestamp
  const expiresAt = Math.floor(Date.now() / 1000) + tokens.expires_in;

  // Store tokens (in-memory only, per ADR-0015)
  options.tokenStore.setTokens({
    accessToken: tokens.access_token,
    refreshToken: tokens.refresh_token,
    idToken: tokens.id_token,
    expiresAt,
  });

  // Caller performs the actual navigation (SPA client-side routing, e.g.
  // react-router's navigate()). A full-page navigation here (e.g.
  // window.location.replace) would immediately discard the tokens just
  // written above, since they are held in an in-memory JS variable
  // (ADR-0015) that a page reload wipes out.
  const redirectPath = validateSameOriginPath(flowState.originalPath);
  return {
    redirectPath,
    currentUser: { id: claims.sub, email: typeof claims.email === "string" ? claims.email : "" },
  };
}

async function exchangeCodeForTokens(options: {
  hydraPublicUrl: string;
  code: string;
  codeVerifier: string;
  clientId: string;
  redirectUri: string;
}): Promise<HydraTokenResponse> {
  const response = await fetch(`${options.hydraPublicUrl}/oauth2/token`, {
    method: "POST",
    headers: {
      "Content-Type": "application/x-www-form-urlencoded",
    },
    body: new URLSearchParams({
      grant_type: "authorization_code",
      code: options.code,
      client_id: options.clientId,
      code_verifier: options.codeVerifier,
      redirect_uri: options.redirectUri,
    }).toString(),
  });

  if (!response.ok) {
    const error = await response.text();
    throw new Error(`Token exchange failed: ${response.status} ${error}`);
  }

  return response.json();
}

async function verifyIdToken(options: {
  idToken: string;
  hydraPublicUrl: string;
  hydraIssuer?: string;
  clientId: string;
  nonce: string;
}): Promise<IDTokenClaims> {
  // Create JWKS using Hydra's public keys
  const jwks = createRemoteJWKSet(new URL(`${options.hydraPublicUrl}/.well-known/jwks.json`));

  try {
    // Hydra emits `iss` exactly as configured in urls.self.issuer, which
    // operators may set with or without a trailing slash - accept both
    // forms rather than assuming hydraPublicUrl (used elsewhere to build
    // request URLs, where a trailing slash is unwanted) is the exact iss
    // string.
    const issuer = (options.hydraIssuer || options.hydraPublicUrl).replace(/\/$/, "");
    const acceptedIssuers = [issuer, `${issuer}/`];
    const verified = await jwtVerify(options.idToken, jwks, {
      issuer: acceptedIssuers,
      audience: options.clientId,
    });

    const claims = verified.payload as IDTokenClaims;

    // Verify nonce for replay protection
    if (claims.nonce !== options.nonce) {
      throw new Error("Nonce mismatch in ID token");
    }

    // Verify expiration
    const now = Math.floor(Date.now() / 1000);
    if (claims.exp < now) {
      throw new Error("ID token has expired");
    }

    return claims;
  } catch (error) {
    throw new Error(`ID token verification failed: ${error instanceof Error ? error.message : String(error)}`);
  }
}
