import type { ApiClients } from "@minerva/api-client";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import type { CommandResource } from "./command-items";
import { useEnvironmentResources } from "./use-environment-resources";

interface Input {
  apiClients: ApiClients;
  /** Loaded only once the palette is open. */
  enabled: boolean;
  projectId: string;
  environmentId: string;
  databasesPath: string;
  label: (name: string) => string;
}

/** The Databases of the current Environment as palette entries; none outside an Environment. */
export function useDatabaseResources({
  apiClients,
  enabled,
  projectId,
  environmentId,
  databasesPath,
  label,
}: Input): CommandResource[] {
  return useEnvironmentResources({
    enabled,
    projectId,
    environmentId,
    queryKey: ["databases", projectId, environmentId],
    list: async () => await apiClients.databaseAdmin.listDatabases({ projectId, environmentId }),
    items: (response) => response.databases,
    toResource: (db) => {
      const name = db.displayName;
      return {
        id: `database:${db.databaseId}`,
        label: label(name),
        keywords: [name, "database"],
        to: `${databasesPath}/${formatScopedParam(name, db.databaseId)}`,
      };
    },
  });
}
