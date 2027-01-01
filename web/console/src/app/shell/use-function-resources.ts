import type { ApiClients } from "@minerva/api-client";
import { displayNameOf } from "../../features/functions/function-model";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import type { CommandResource } from "./command-items";
import { useEnvironmentResources } from "./use-environment-resources";

interface Input {
  apiClients: ApiClients;
  /** Loaded only once the palette is open. */
  enabled: boolean;
  projectId: string;
  environmentId: string;
  functionsPath: string;
  label: (name: string) => string;
}

/** The Functions of the current Environment as palette entries; none outside an Environment. */
export function useFunctionResources({
  apiClients,
  enabled,
  projectId,
  environmentId,
  functionsPath,
  label,
}: Input): CommandResource[] {
  return useEnvironmentResources({
    enabled,
    projectId,
    environmentId,
    queryKey: ["functions", projectId, environmentId],
    list: async () => await apiClients.functionAdmin.listFunctions({ projectId, environmentId }),
    items: (response) => response.functions,
    toResource: (fn) => {
      const name = displayNameOf(fn);
      return {
        id: `function:${fn.functionId}`,
        label: label(name),
        keywords: [name, "function"],
        to: `${functionsPath}/${formatScopedParam(name, fn.functionId)}`,
      };
    },
  });
}
