import React from "react";
import ReactDOM from "react-dom/client";
import { RouterProvider } from "react-router-dom";
import { Providers } from "./app/providers";
import { router } from "./app/router";
import { loadRuntimeConfig, setRuntimeConfig } from "./lib/runtime-config";
import "./index.css";

const root = document.getElementById("root");
if (!root) throw new Error("Root element not found");

// Runtime config (ADR-0016) must resolve before anything else renders,
// since getAuthConfig()/buildOperatorApiClients() reads throughout the app
// assume it's already set. loadRuntimeConfig() always resolves (falling
// back to build-time env vars on any fetch/parse failure), so this never
// blocks indefinitely. Same bootstrap as Tenant Console's main.tsx.
async function bootstrap(): Promise<void> {
  // Statically false in every build, so the mocks never reach dist.
  if (import.meta.env.VITE_MOCK) {
    const { startMocking } = await import("@minerva/mocks/browser");
    await startMocking();
  }
  setRuntimeConfig(await loadRuntimeConfig());

  ReactDOM.createRoot(root!).render(
    <React.StrictMode>
      <Providers>
        <RouterProvider router={router} />
      </Providers>
    </React.StrictMode>,
  );
}

void bootstrap();
