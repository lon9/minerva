import { createOperatorApiClients, createTransport, type OperatorApiClients } from "@minerva/api-client";
import { createAuthInterceptor, createTokenRefresher, tokenStore } from "@minerva/auth";
import { getRuntimeConfig } from "./runtime-config";

interface AuthTokenAccessors {
  getAccessToken: () => string | null;
  getRefreshToken: () => string | null;
  getExpiresAt: () => number | null;
}

/**
 * Builds Operator Console's two-transport client set (ADR-0022):
 * iamAdmin/projectAdmin on the public "web" entrypoint (apiBaseUrl),
 * iamPlatformAdmin on the internal-only entrypoint (platformApiBaseUrl).
 * Centralized here rather than duplicated per feature module (Tenant
 * Console's own convention) because getting the two base URLs swapped
 * would silently misroute IamPlatformAdminService calls onto the public
 * entrypoint - the one mistake ADR-0022's whole design exists to prevent.
 */
export function buildOperatorApiClients(auth: AuthTokenAccessors): OperatorApiClients {
  const config = getRuntimeConfig();

  const interceptor = createAuthInterceptor({
    getAccessToken: auth.getAccessToken,
    getRefreshToken: auth.getRefreshToken,
    getExpiresAt: auth.getExpiresAt,
    refreshTokens: createTokenRefresher({
      hydraPublicUrl: config.hydraPublicUrl,
      clientId: config.hydraClientId,
      redirectUri: config.redirectUri,
      tokenStore,
    }),
  });
  const publicTransport = createTransport({ baseUrl: config.apiBaseUrl, interceptors: [interceptor] });
  const platformTransport = createTransport({ baseUrl: config.platformApiBaseUrl, interceptors: [interceptor] });

  return createOperatorApiClients(publicTransport, platformTransport);
}
