import { generateCodeChallenge, generateCodeVerifier, generateNonce, generateState } from "./pkce";
import { saveAuthFlowState, validateSameOriginPath } from "./utils";

// GATEWAY_AUDIENCE is the single JWT audience Web Console requests. It
// must be kept equal to cmd/iam-authz's IAM_AUTHZ_JWT_AUDIENCE and to
// hydralogin.GatewayAudience (services/iam/admin/hydralogin/hydra_client.go),
// which is what Web Console's Hydra client is registered as allowed to
// request - otherwise the issued token's `aud` claim is empty and
// ForwardAuth rejects it.
const GATEWAY_AUDIENCE = "minerva-gateway";

export interface HandleLoginOptions {
  hydraPublicUrl: string;
  clientId: string;
  redirectUri: string;
  originalPath: string;
}

/**
 * Initiates OAuth2 Authorization Code + PKCE flow.
 * Saves PKCE values and original path to sessionStorage, then redirects to Hydra.
 * Per design doc 5 step 1.
 */
export async function handleLogin(options: HandleLoginOptions): Promise<void> {
  // Validate that originalPath is same-origin relative (open-redirect guard)
  const validatedPath = validateSameOriginPath(options.originalPath);

  // Generate PKCE parameters
  const codeVerifier = generateCodeVerifier();
  const codeChallenge = await generateCodeChallenge(codeVerifier);
  const state = generateState();
  const nonce = generateNonce();

  // Save to sessionStorage for callback handler to verify
  saveAuthFlowState(codeVerifier, state, nonce, validatedPath);

  // Build authorization URL
  const params = new URLSearchParams({
    response_type: "code",
    client_id: options.clientId,
    redirect_uri: options.redirectUri,
    scope: "openid offline_access",
    audience: GATEWAY_AUDIENCE,
    code_challenge: codeChallenge,
    code_challenge_method: "S256",
    state,
    nonce,
  });

  const authUrl = `${options.hydraPublicUrl}/oauth2/auth?${params.toString()}`;

  // Full-page redirect to Hydra
  window.location.assign(authUrl);
}
