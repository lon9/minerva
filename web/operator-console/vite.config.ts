import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { mockPlugin } from "@minerva/mocks/vite";

export default defineConfig({
  plugins: [react(), mockPlugin({ clientId: "operator-console", port: 5174 })],
  server: {
    port: 5174,
    open: false,
    middlewareMode: false,
    // See web/console/vite.config.ts's identical proxy for why: routed
    // through the local Traefik instance so ForwardAuth actually runs.
    // IamAdminService/ProjectService stay on the public "web" entryPoint
    // (:8000) - Operator Console still needs ListProjects (the project picker,
    // ADR-0023 Decision 4) from there. IamPlatformAdminService (including
    // ListAllUsers, GrantOperator's user lookup, design doc 10.6),
    // AuditPlatformAdminService, ApplicationPlatformAdminService, and Notification
    // Service's Operator-only platform-admin variant are routed to the separate "internal"
    // entryPoint (:8001, deploy/dev/traefik/local/platform-admin-routers.yml,
    // audit-platform-routers.yml, application-platform-routers.yml, and
    // notification-platform-routers.yml)
    // instead - Operator-only RPCs must never share the public entryPoint,
    // even in local dev (ADR-0022).
    proxy: {
      "/paas.iam.v1.IamAdminService": "http://localhost:8000",
      "/paas.project.v1.ProjectService": "http://localhost:8000",
      "/paas.iam.v1.IamPlatformAdminService": "http://localhost:8001",
      "/paas.project.v1.ProjectPlatformAdminService": "http://localhost:8001",
      "/paas.application.v1.ApplicationPlatformAdminService": "http://localhost:8001",
      "/paas.audit.v1.AuditPlatformAdminService": "http://localhost:8001",
      "/paas.notification.v1.NotificationPlatformAdminService": "http://localhost:8001",
      "/paas.routing.v1.RoutingPlatformAdminService": "http://localhost:8001",
      "/paas.database.v1.DatabasePlatformAdminService": "http://localhost:8001",
      "/paas.manifest.v1.ManifestPlatformAdminService": "http://localhost:8001",
      "/paas.metering.v1.MeteringPlatformAdminService": "http://localhost:8001",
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
