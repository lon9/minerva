/** The OAuth2 client settings a console's login/callback/logout pages need. */
export interface AuthConfig {
  hydraPublicUrl: string;
  /** The ID token's `iss` when it differs from hydraPublicUrl; empty means the same. */
  hydraIssuer?: string;
  clientId: string;
  redirectUri: string;
}

/**
 * Each console supplies its own getAuthConfig (its runtime-config shape
 * differs), so the shared pages can be built once and tested without a
 * runtime-config module.
 */
export interface AuthPageOptions {
  getAuthConfig: () => AuthConfig;
}
