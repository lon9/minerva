export interface RuntimeConfig {
  hydraPublicUrl: string;
  /** The ID token's `iss` when Hydra's issuer differs from hydraPublicUrl; omitted/empty means the same. */
  hydraIssuer?: string;
  hydraClientId: string;
  redirectUri: string;
  apiBaseUrl: string;
  platformApiBaseUrl: string;
  /** Entry points for the monitoring stack (DES-24). Optional: a link is shown only when its URL is set. */
  grafanaUrl?: string;
  alertmanagerUrl?: string;
  runbookUrl?: string;
}

const REQUIRED_STRING_KEYS = [
  "hydraPublicUrl",
  "hydraClientId",
  "redirectUri",
  "apiBaseUrl",
  "platformApiBaseUrl",
] as const;

function isRuntimeConfig(value: unknown): value is RuntimeConfig {
  if (typeof value !== "object" || value === null) return false;
  const record = value as Record<string, unknown>;
  return REQUIRED_STRING_KEYS.every((key) => typeof record[key] === "string");
}

function envFallback(): RuntimeConfig {
  return {
    hydraPublicUrl: import.meta.env.VITE_HYDRA_PUBLIC_URL,
    hydraIssuer: import.meta.env.VITE_HYDRA_ISSUER || undefined,
    hydraClientId: import.meta.env.VITE_HYDRA_CLIENT_ID,
    redirectUri: import.meta.env.VITE_WEB_CONSOLE_REDIRECT_URI,
    apiBaseUrl: import.meta.env.VITE_API_BASE_URL || "",
    platformApiBaseUrl: import.meta.env.VITE_PLATFORM_API_BASE_URL || "",
    grafanaUrl: import.meta.env.VITE_GRAFANA_URL || undefined,
    alertmanagerUrl: import.meta.env.VITE_ALERTMANAGER_URL || undefined,
    runbookUrl: import.meta.env.VITE_RUNBOOK_URL || undefined,
  };
}

/**
 * Fetches the runtime config the delivery container's entrypoint generates
 * from env vars at container start (ADR-0016, deploy/images/web-console - the same
 * pattern Tenant Console uses). Falls back to Vite build-time env vars when
 * /config.json is absent or malformed - local `vite dev` has no entrypoint
 * to generate it. platformApiBaseUrl is Operator Console's own addition:
 * IamPlatformAdminService lives on a separate network boundary from
 * apiBaseUrl's IamAdminService/ProjectService (ADR-0022), so it needs its
 * own base URL.
 */
export async function loadRuntimeConfig(): Promise<RuntimeConfig> {
  try {
    const response = await fetch("/config.json");
    if (!response.ok) return envFallback();
    const json: unknown = await response.json();
    return isRuntimeConfig(json) ? json : envFallback();
  } catch {
    return envFallback();
  }
}

let current: RuntimeConfig | null = null;

export function setRuntimeConfig(config: RuntimeConfig): void {
  current = config;
}

export function getRuntimeConfig(): RuntimeConfig {
  if (!current) {
    throw new Error("Runtime config accessed before loadRuntimeConfig() resolved (see main.tsx bootstrap)");
  }
  return current;
}
