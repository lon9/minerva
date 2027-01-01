import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";
import type { Plugin } from "vite";
import { createMockIdp } from "./idp.ts";

export const MOCK_MODE = "mock";
// Matches the local dev cluster's apps-forward port, which the visual baselines were captured with.
const MOCK_APPS_PUBLIC_PORT = "9443";

const require = createRequire(import.meta.url);
const workerPath = join(dirname(require.resolve("msw/package.json")), "lib", "mockServiceWorker.js");

/**
 * Dev-server-only plugin for `vite --mode mock`: serves the mock IdP and the
 * MSW service worker script from node_modules. Nothing is written to public/,
 * so `vite build` can never ship either.
 */
export interface MockPluginOptions {
  /** OAuth client id the app logs in with (e.g. "web-console"). */
  clientId: string;
  /** Dev server port; the IdP and the redirect URI live on this origin. */
  port: number;
}

export function mockPlugin({ clientId, port }: MockPluginOptions): Plugin {
  const idp = createMockIdp();
  const origin = `http://localhost:${port}`;
  const envDefine = (name: string, value: string): [string, string] => [
    `import.meta.env.${name}`,
    JSON.stringify(value),
  ];
  return {
    name: "minerva-mock",
    apply: (_config, env) => env.command === "serve" && env.mode === MOCK_MODE,
    // Point the unchanged auth code at the mock IdP on this origin, overriding
    // whatever .env says. Only exists in mock mode, so builds are untouched.
    config: () => ({
      define: Object.fromEntries([
        envDefine("VITE_MOCK", "1"),
        envDefine("VITE_HYDRA_PUBLIC_URL", origin),
        envDefine("VITE_HYDRA_CLIENT_ID", clientId),
        envDefine("VITE_WEB_CONSOLE_REDIRECT_URI", `${origin}/auth/callback`),
        envDefine("VITE_API_BASE_URL", ""),
        // Pinned so rendered output (visual baselines) never depends on a
        // developer's gitignored .env; CI has none.
        envDefine("VITE_APPS_PUBLIC_PORT", MOCK_APPS_PUBLIC_PORT),
      ]),
    }),
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        if (req.url?.split("?")[0] === "/mockServiceWorker.js") {
          res.setHeader("Content-Type", "text/javascript");
          res.end(readFileSync(workerPath));
          return;
        }
        idp(req, res, next);
      });
    },
  };
}
