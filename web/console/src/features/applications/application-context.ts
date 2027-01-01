import type { ApiClients, Application } from "@minerva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { useOutletContext } from "react-router-dom";

/** What the detail page hands to its tab routes. */
export interface ApplicationDetailContext {
  application: Application;
  apiClients: ApiClients;
}

export function useApplicationContext(): ApplicationDetailContext {
  return useOutletContext<ApplicationDetailContext>();
}

/** The list and the detail page cache the same Application under different keys. */
export function invalidateApplications(queryClient: QueryClient): Promise<unknown> {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: ["applications"] }),
    queryClient.invalidateQueries({ queryKey: ["application"] }),
  ]);
}
