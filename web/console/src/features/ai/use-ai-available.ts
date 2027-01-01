import type { ApiClients } from "@minerva/api-client";
import { useQuery } from "@tanstack/react-query";
import { AI_QUERY_KEY } from "./query-keys";

/**
 * Whether AI features resolve to an enabled credential for the Project. A courtesy
 * for hiding buttons: a failed lookup counts as unavailable, and the server still
 * enforces ai.models.use and the credential on every call.
 */
export function useAiAvailable(apiClients: ApiClients, projectId: string): boolean {
  const { data } = useQuery({
    queryKey: [AI_QUERY_KEY, "effective", projectId],
    queryFn: async () => await apiClients.ai.getEffectiveAiCredential({ projectId }),
    enabled: projectId !== "",
    retry: false,
  });
  return data?.available === true;
}
