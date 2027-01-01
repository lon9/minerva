import { useQuery } from "@tanstack/react-query";
import type { CommandResource } from "./command-items";

interface Input<Response, Item> {
  /** Loaded only once the palette is open. */
  enabled: boolean;
  projectId: string;
  environmentId: string;
  /** The list screen's own key, so an open list costs no extra request. */
  queryKey: readonly unknown[];
  list: () => Promise<Response>;
  items: (response: Response) => readonly Item[];
  toResource: (item: Item) => CommandResource;
}

/** The resources of one kind in the current Environment as palette entries; none outside an Environment. */
export function useEnvironmentResources<Response, Item>({
  enabled,
  projectId,
  environmentId,
  queryKey,
  list,
  items,
  toResource,
}: Input<Response, Item>): CommandResource[] {
  const { data } = useQuery({
    queryKey,
    queryFn: list,
    enabled: enabled && projectId !== "" && environmentId !== "",
  });
  return data === undefined ? [] : items(data).map(toResource);
}
