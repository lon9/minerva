/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** "1" under `pnpm dev:mock` (injected by @minerva/mocks/vite); undefined in every build. */
  readonly VITE_MOCK?: string;
  readonly VITE_HYDRA_PUBLIC_URL: string;
  readonly VITE_HYDRA_ISSUER?: string;
  readonly VITE_HYDRA_CLIENT_ID: string;
  readonly VITE_WEB_CONSOLE_REDIRECT_URI: string;
  readonly VITE_API_BASE_URL: string;
  readonly VITE_GRAFANA_URL?: string;
  readonly VITE_ALERTMANAGER_URL?: string;
  readonly VITE_RUNBOOK_URL?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
