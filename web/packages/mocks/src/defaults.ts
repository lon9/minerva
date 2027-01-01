import type { JsonObject } from "@bufbuild/protobuf";
import type { Override } from "./handlers";

/**
 * Screen-wide assumptions applied under every override and kept across
 * reset(). Without these, generated values make screens render an error or
 * "not enabled" page, which would pass a11y/visual checks for the wrong reason.
 */

/** Execution-platform services are OPT_IN per Project; report them all as enabled. */
export const ENABLED_SERVICE_NAMES = [
  "application",
  "build",
  "release",
  "config",
  "function",
  "database",
  "storage",
  "registry",
  "pubsub",
  "kv",
  "workspace",
  "secret",
  "ai",
] as const;

export const defaultOverrides: Readonly<Record<string, Override>> = {
  "paas.project.v1.ProjectService/ListEnabledServices": {
    enabledServices: ENABLED_SERVICE_NAMES.map((serviceName) => ({
      serviceName,
      status: { phase: "RESOURCE_PHASE_AVAILABLE" },
    })),
  },
  // A generated Secret would carry delete_time and so render as deleted.
  "paas.secret.v1.SecretService/ListSecrets": {
    secrets: [
      {
        secretId: "sec-mockdbpass",
        name: "db-password",
        description: "Primary database password",
        createTime: "2026-10-20T09:00:00Z",
      },
    ],
  },
};

/**
 * Server-streaming RPCs that deliver a fixed set of messages and then end.
 * Streams not listed here stay open with no events (a quiet Watch).
 */
export const defaultStreams: Readonly<Record<string, readonly JsonObject[]>> = {
  "paas.workloadobs.v1.WorkloadObservabilityService/GetWorkloadLogs": [
    { time: "2026-10-20T09:00:00Z", pod: "web-0", container: "app", message: "server listening on :8080" },
    { time: "2026-10-20T09:00:01Z", pod: "web-0", container: "app", message: "GET /healthz 200" },
    { time: "2026-10-20T09:00:02Z", pod: "web-0", container: "app", message: "GET / 200" },
  ],
};
