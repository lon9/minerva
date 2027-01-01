import { getRuntimeConfig } from "../../lib/runtime-config";

export interface AuthConfig {
  hydraPublicUrl: string;
  hydraIssuer?: string;
  clientId: string;
  redirectUri: string;
}

/**
 * Centralizes the OAuth2 client settings (design doc 5章, reused for
 * Operator Console per ADR-0017/ADR-0022) so login/callback pages can be
 * tested by mocking this module instead of runtime-config. Values come from
 * the runtime config bootstrapped in main.tsx (ADR-0016), not
 * import.meta.env directly - the delivery container injects these
 * per-deployment without a rebuild.
 */
export function getAuthConfig(): AuthConfig {
  const config = getRuntimeConfig();
  return {
    hydraPublicUrl: config.hydraPublicUrl,
    hydraIssuer: config.hydraIssuer,
    clientId: config.hydraClientId,
    redirectUri: config.redirectUri,
  };
}
