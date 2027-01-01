import type { ApiClients } from "@minerva/api-client";
import React, { createContext, useContext } from "react";

const ApiClientsContext = createContext<ApiClients | null>(null);

/** Gives route-level components (scope resolvers, shell) the shell's single ApiClients instance. */
export function ApiClientsProvider({
  apiClients,
  children,
}: {
  apiClients: ApiClients;
  children: React.ReactNode;
}): React.ReactElement {
  return <ApiClientsContext.Provider value={apiClients}>{children}</ApiClientsContext.Provider>;
}

export function useApiClients(): ApiClients {
  const apiClients = useContext(ApiClientsContext);
  if (!apiClients) throw new Error("useApiClients must be used within an ApiClientsProvider");
  return apiClients;
}
