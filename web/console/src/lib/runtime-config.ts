export interface RuntimeConfig {
  hydraPublicUrl: string;
  /** The ID token's `iss` when Hydra's issuer differs from hydraPublicUrl; omitted/empty means the same. */
  hydraIssuer?: string;
  hydraClientId: string;
  redirectUri: string;
  apiBaseUrl: string;
  /** Port Applications and Functions are served on; empty means the standard 443. */
  appsPublicPort?: string;
}

const REQUIRED_STRING_KEYS = ["hydraPublicUrl", "hydraClientId", "redirectUri", "apiBaseUrl"] as const;

function isRuntimeConfig(value: unknown): value is RuntimeConfig {
  if (typeof value !== "object" || value === null) return false;
  const record = value as Record<string, unknown>;
  return REQUIRED_STRING_KEYS.every((key) => typeof record[key] === "string");
}

function envFallback(): RuntimeConfig {
  return {
    hydraPublicUrl: import.meta.env.VITE_HYDRA_PUBLIC_URL,
    hydraClientId: import.meta.env.VITE_HYDRA_CLIENT_ID,
    redirectUri: import.meta.env.VITE_WEB_CONSOLE_REDIRECT_URI,
    apiBaseUrl: import.meta.env.VITE_API_BASE_URL || "",
    appsPublicPort: import.meta.env.VITE_APPS_PUBLIC_PORT || "",
  };
}

/**
 * Fetches the runtime config the delivery container's entrypoint generates
 * from env vars at container start (ADR-0016, deploy/images/web-console). Falls
 * back to Vite build-time env vars when /config.json is absent or
 * malformed - local `vite dev` has no entrypoint to generate it.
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

/** The non-standard port workloads are served on, "" for the standard 443 (or before the config loads). */
export function getAppsPublicPort(): string {
  return current?.appsPublicPort ?? "";
}
