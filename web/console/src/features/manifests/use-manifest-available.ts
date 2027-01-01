import type { ApiClients } from "@minerva/api-client";
import { useQuery } from "@tanstack/react-query";

/**
 * Whether this installation has the manifest service: it is then listed among
 * the services every Project has (it is always on). A failed lookup counts as unavailable, so
 * no entry point is shown; the server still checks every call.
 */
export function useManifestAvailable(
  apiClients: ApiClients,
  projectId: string,
): { available: boolean; pending: boolean } {
  const { data, isLoading } = useQuery({
    queryKey: ["available-services", projectId],
    queryFn: async () => await apiClients.projectAdmin.listAvailableServices({ projectId }),
    enabled: projectId !== "",
    retry: false,
  });
  return { available: data?.alwaysOnServices.includes("manifest") ?? false, pending: isLoading };
}
