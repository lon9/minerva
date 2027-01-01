import { type ApiClients, PrincipalType } from "@minerva/api-client";
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { useOrganizationUsers } from "./use-organization-users";

interface PrincipalRef {
  principalType?: number;
  principalId?: string;
}

/**
 * Resolves a principal to the name people know it by: an Organization member's
 * email, a service account's or group's name. A principal that cannot be
 * resolved (a user outside the Organization, or still loading) shows its id.
 */
export function usePrincipalNames(
  apiClients: ApiClients,
  projectId: string,
): (principal: PrincipalRef | undefined) => string {
  const { users } = useOrganizationUsers(apiClients);
  const serviceAccounts = useQuery({
    queryKey: ["service-accounts-lookup", projectId],
    queryFn: async () => await apiClients.iamAdmin.listServiceAccounts({ projectId }),
    enabled: projectId !== "",
  });
  const groups = useQuery({
    queryKey: ["groups-lookup", projectId],
    queryFn: async () => await apiClients.iamAdmin.listGroups({ projectId }),
    enabled: projectId !== "",
  });

  const namesByType = useMemo(
    () =>
      new Map<number, Map<string, string>>([
        [PrincipalType.USER, new Map(users.map((user) => [user.id, user.email]))],
        [
          PrincipalType.SERVICE_ACCOUNT,
          new Map((serviceAccounts.data?.serviceAccounts ?? []).map((sa) => [sa.serviceAccountId, sa.name])),
        ],
        [PrincipalType.GROUP, new Map((groups.data?.groups ?? []).map((group) => [group.groupId, group.name]))],
      ]),
    [users, serviceAccounts.data, groups.data],
  );

  return (principal) => {
    const id = principal?.principalId ?? "";
    return namesByType.get(principal?.principalType ?? -1)?.get(id) ?? id;
  };
}
