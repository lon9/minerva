import type { ApiClients } from "@minerva/api-client";
import { useQuery } from "@tanstack/react-query";

/**
 * Whether the Project's workload cluster can run Buildpacks builds, which also
 * build every Function from source. Buildpacks has amd64 builders only
 * (ADR-0144). Until the Project is read, or if it cannot be, the answer is yes:
 * the server refuses what the cluster cannot build.
 */
export function useBuildpacksAvailable(apiClients: ApiClients, projectId: string): boolean {
  const { data: clusterArch } = useQuery({
    queryKey: ["project-cluster-arch", projectId],
    queryFn: async () => (await apiClients.projectAdmin.getProject({ projectId })).clusterArch,
    enabled: projectId !== "",
    // A Project never changes cluster.
    staleTime: Number.POSITIVE_INFINITY,
  });
  return clusterArch !== "arm64";
}
