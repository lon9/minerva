import type { ApiClients, KVStore } from "@minerva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { useOutletContext } from "react-router-dom";

/** What the detail page hands to its tab routes. */
export interface KVDetailContext {
  store: KVStore;
  apiClients: ApiClients;
}

export function useKVContext(): KVDetailContext {
  return useOutletContext<KVDetailContext>();
}

/** The list and the detail page cache the same KVStore under different keys. */
export function invalidateKVStores(queryClient: QueryClient): Promise<unknown> {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: ["kv-stores"] }),
    queryClient.invalidateQueries({ queryKey: ["kv-store"] }),
  ]);
}
