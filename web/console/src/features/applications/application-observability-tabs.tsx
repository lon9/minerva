import { WorkloadKind } from "@minerva/api-client";
import React from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { useApplicationContext } from "./application-context";
import { WorkloadLogs } from "./workload-logs";
import { WorkloadMetrics } from "./workload-metrics";

// Runtime logs and fixed metric series of one Application. The queries are
// fixed templates on the server (workload-observability-design.md); the
// server's CheckPermission is the only authorization decision.
function useWorkloadProps() {
  const { application, apiClients } = useApplicationContext();
  const { projectId, environmentId } = useCurrentProject();
  return {
    apiClients,
    projectId,
    environmentId,
    workloadKind: WorkloadKind.APPLICATION,
    workloadId: application.applicationId,
  };
}

export function ApplicationLogsTab(): React.ReactElement {
  return <WorkloadLogs {...useWorkloadProps()} />;
}

export function ApplicationMetricsTab(): React.ReactElement {
  return <WorkloadMetrics {...useWorkloadProps()} />;
}
