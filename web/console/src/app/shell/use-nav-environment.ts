import { useQuery } from "@tanstack/react-query";
import { useApiClients } from "../../lib/api-clients-context";
import { readLastEnvironment } from "../../lib/routing/last-scope";
import { formatScopedParam } from "../../lib/routing/scoped-id";

interface NavEnvironmentInput {
  projectId: string;
  /** The `:env` param when the URL is inside an Environment. */
  urlEnvParam: string | undefined;
}

/**
 * Which Environment the nav links environment-scoped pages through: the one in
 * the URL, else the last one used in this Project, else the Project's first.
 * Null while unknown or when the Project has none.
 */
export function useNavEnvironment({ projectId, urlEnvParam }: NavEnvironmentInput): string | null {
  const apiClients = useApiClients();
  const needsLookup = projectId !== "" && !urlEnvParam;
  const { data } = useQuery({
    queryKey: ["nav-environments", projectId],
    queryFn: async () => (await apiClients.projectAdmin.listEnvironments({ projectId })).environments,
    enabled: needsLookup,
  });

  if (urlEnvParam) return urlEnvParam;
  if (!needsLookup || !data) return null;

  // The remembered param may name an Environment deleted since; trust it only if it is still listed.
  const remembered = readLastEnvironment(projectId);
  const known = data.map((env) => formatScopedParam(env.name, env.environmentId));
  if (remembered && known.includes(remembered)) return remembered;
  return known[0] ?? null;
}
