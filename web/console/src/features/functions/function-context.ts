import type { ApiClients, Function as FunctionResource } from "@minerva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { useOutletContext } from "react-router-dom";

/** What the detail page hands to its tab routes. */
export interface FunctionDetailContext {
  fn: FunctionResource;
  apiClients: ApiClients;
}

export function useFunctionContext(): FunctionDetailContext {
  return useOutletContext<FunctionDetailContext>();
}

/** The list and the detail page cache the same Function under different keys. */
export function invalidateFunctions(queryClient: QueryClient): Promise<unknown> {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: ["functions"] }),
    queryClient.invalidateQueries({ queryKey: ["function"] }),
  ]);
}
