import type { ApiClients, Database } from "@minerva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { useOutletContext } from "react-router-dom";

/** What the detail page hands to its tab routes. */
export interface DatabaseDetailContext {
  db: Database;
  apiClients: ApiClients;
}

export function useDatabaseContext(): DatabaseDetailContext {
  return useOutletContext<DatabaseDetailContext>();
}

/** The list and the detail page cache the same Database under different keys. */
export function invalidateDatabases(queryClient: QueryClient): Promise<unknown> {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: ["databases"] }),
    queryClient.invalidateQueries({ queryKey: ["database"] }),
  ]);
}
