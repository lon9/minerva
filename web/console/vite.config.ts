import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { mockPlugin } from "@minerva/mocks/vite";

export default defineConfig({
  plugins: [react(), mockPlugin({ clientId: "web-console", port: 5173 })],
  server: {
    port: 5173,
    open: false,
    middlewareMode: false,
    // Routed through the local Traefik instance (docker-compose.yml,
    // deploy/dev/traefik/local/*.yml) rather than straight to iam-admin, so
    // ForwardAuth actually runs and sets the X-Minerva-Principal-* headers
    // services/iam/admin/connect_server.go requires - mirroring production
    // (deploy/helm/traefik/dynamic/routers.yml) instead of bypassing it. The Connect
    // client's default same-origin baseUrl (VITE_API_BASE_URL unset, see
    // src/lib/runtime-config.ts) keeps working unchanged since this proxy
    // is server-to-server (no CORS involved).
    proxy: {
      "/paas.iam.v1.IamAdminService": "http://localhost:8000",
      "/paas.project.v1.ProjectService": "http://localhost:8000",
      "/paas.audit.v1.AuditService": "http://localhost:8000",
      "/paas.notification.v1.NotificationService": "http://localhost:8000",
      "/paas.metering.v1.MeteringService": "http://localhost:8000",
      "/paas.organization.v1.OrganizationService": "http://localhost:8000",
      "/paas.application.v1.ApplicationService": "http://localhost:8000",
      "/paas.application.v1.JobService": "http://localhost:8000",
      "/paas.application.v1.VolumeService": "http://localhost:8000",
      "/paas.application.v1.GitCredentialService": "http://localhost:8000",
      "/paas.application.v1.GitHubAppService": "http://localhost:8000",
      "/paas.workloadobs.v1.WorkloadObservabilityService": "http://localhost:8000",
      "/paas.build.v1.BuildService": "http://localhost:8000",
      "/paas.release.v1.ReleaseService": "http://localhost:8000",
      "/paas.config.v1.ConfigService": "http://localhost:8000",
      "/paas.storage.v1.StorageService": "http://localhost:8000",
      "/paas.registry.v1.RegistryService": "http://localhost:8000",
      "/paas.routing.v1.RoutingService": "http://localhost:8000",
      "/paas.pubsub.v1.PubSubService": "http://localhost:8000",
      "/paas.function.v1.FunctionService": "http://localhost:8000",
      "/paas.database.v1.DatabaseService": "http://localhost:8000",
      "/paas.kv.v1.KVService": "http://localhost:8000",
      "/paas.secret.v1.SecretService": "http://localhost:8000",
      "/paas.manifest.v1.ManifestService": "http://localhost:8000",
      "/paas.ai.v1.AiService": "http://localhost:8000",
    },
  },
  build: {
    target: ["chrome100", "firefox100", "safari14"],
    sourcemap: true,
  },
  test: {
    globals: true,
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
  },
});
