import type { ApiClients } from "@minerva/api-client";
import { useQuery } from "@tanstack/react-query";
import { useCurrentProject } from "./current-project-context";

/**
 * The Environment named by the URL (`/e/:env`, resolved by EnvironmentScope),
 * plus the Project's Environments for pages that show names. The id is empty
 * outside an Environment route, where no Environment is selected.
 */
export function useCurrentEnvironment(apiClients: ApiClients) {
  const { projectId, environmentId } = useCurrentProject();

  const { data, isSuccess } = useQuery({
    queryKey: ["environments", projectId],
    queryFn: async () => await apiClients.projectAdmin.listEnvironments({ projectId }),
    enabled: projectId !== "",
  });

  return { environments: data?.environments ?? [], environmentId, isLoaded: isSuccess };
}
