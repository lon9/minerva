import type { Environment } from "@minerva/api-client";
import { useQueries } from "@tanstack/react-query";

interface FanoutOptions<Response, Item> {
  /** First element of the query key; shared with the matching list page so both reuse one cache entry. */
  key: string;
  projectId: string;
  environments: readonly Environment[];
  fetch: (environmentId: string) => Promise<Response>;
  /** False skips the requests entirely (a service that is not enabled for the Project); the result is then empty and settled. */
  enabled?: boolean;
  select: (response: Response) => readonly Item[];
}

export interface FanoutResult<Item> {
  items: readonly Item[];
  isPending: boolean;
  isError: boolean;
  refetch: () => void;
}

/**
 * Runs one list RPC per Environment in parallel and merges the first pages.
 * A failed Environment makes the whole result an error rather than a silent
 * undercount, but the items that did load are still returned.
 */
export function useEnvironmentFanout<Response, Item>({
  key,
  projectId,
  environments,
  fetch,
  enabled = true,
  select,
}: FanoutOptions<Response, Item>): FanoutResult<Item> {
  const results = useQueries({
    queries: environments.map((environment) => ({
      queryKey: [key, projectId, environment.environmentId],
      queryFn: async () => await fetch(environment.environmentId),
      enabled,
    })),
  });

  if (!enabled) return { items: [], isPending: false, isError: false, refetch: () => undefined };

  return {
    items: results.flatMap((result) => (result.data ? select(result.data) : [])),
    isPending: results.some((result) => result.isPending),
    isError: results.some((result) => result.isError),
    refetch: () => results.forEach((result) => void result.refetch()),
  };
}
