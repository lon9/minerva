import { WorkloadKind } from "@minerva/api-client";
import React from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { WorkloadLogs } from "../applications/workload-logs";
import { useJobContext } from "./job-context";

/** Output of a Job's runs; the Pod name of a line tells which run wrote it. */
export function JobLogsTab(): React.ReactElement {
  const { job, apiClients } = useJobContext();
  const { projectId, environmentId } = useCurrentProject();
  return (
    <WorkloadLogs
      apiClients={apiClients}
      projectId={projectId}
      environmentId={environmentId}
      workloadKind={WorkloadKind.JOB}
      workloadId={job.jobId}
    />
  );
}
