import { WorkloadKind } from "@minerva/api-client";
import React from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { WorkloadLogs } from "../applications/workload-logs";
import { useFunctionContext } from "./function-context";

/** Runtime logs of one Function; the same screen as an Application's, queried by Function workload. */
export function FunctionLogsTab(): React.ReactElement {
  const { fn, apiClients } = useFunctionContext();
  const { projectId, environmentId } = useCurrentProject();
  return (
    <WorkloadLogs
      apiClients={apiClients}
      projectId={projectId}
      environmentId={environmentId}
      workloadKind={WorkloadKind.FUNCTION}
      workloadId={fn.functionId}
    />
  );
}
