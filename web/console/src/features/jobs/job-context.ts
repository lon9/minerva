import type { ApiClients, Job } from "@minerva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { useOutletContext } from "react-router-dom";

/** What the detail page hands to its tab routes. */
export interface JobDetailContext {
  job: Job;
  apiClients: ApiClients;
}

export function useJobContext(): JobDetailContext {
  return useOutletContext<JobDetailContext>();
}

/** The list and the detail page cache the same Job under different keys. */
export function invalidateJobs(queryClient: QueryClient): Promise<unknown> {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: ["jobs"] }),
    queryClient.invalidateQueries({ queryKey: ["job"] }),
    queryClient.invalidateQueries({ queryKey: ["job-runs"] }),
  ]);
}
