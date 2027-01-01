import type { OperatorApiClients } from "@minerva/api-client";
import { useQuery } from "@tanstack/react-query";
import { PROJECT_DELETIONS_QUERY_KEY } from "../../features/project-deletions/query-keys";
import type { CommandResource } from "./command-items";

/** Same page size as the Project Deletions list; the palette only finds Projects in the first page. */
const PAGE_SIZE = 50;

interface Input {
  apiClients: OperatorApiClients;
  /** Loaded only once the palette is open. */
  enabled: boolean;
  label: (name: string) => string;
}

/** The Projects on their way out (DELETE_REQUESTED/DELETING/DELETED) as palette entries. */
export function useProjectDeletionResources({ apiClients, enabled, label }: Input): CommandResource[] {
  const { data } = useQuery({
    queryKey: [...PROJECT_DELETIONS_QUERY_KEY, "palette"],
    queryFn: () =>
      apiClients.projectPlatformAdmin.listProjectDeletions({ stateFilter: [], pageSize: PAGE_SIZE, pageToken: "" }),
    enabled,
  });

  return (data?.deletions ?? []).map((deletion) => ({
    id: `project-deletion:${deletion.projectId}`,
    label: label(deletion.name),
    keywords: [deletion.name, "project"],
    to: `/project-deletions/${deletion.projectId}`,
  }));
}
