import type { ApiClients } from "@minerva/api-client";
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { useCurrentOrganization } from "../../lib/current-organization-context";

// The most members IamAdminService.ListUsers returns in one page.
const ORGANIZATION_USERS_PAGE_SIZE = 200;

export interface OrganizationUser {
  id: string;
  email: string;
}

/**
 * The Users who are members of the Organization selected in the sidebar - the
 * only Users the tenant console can look up. A user outside the Organization
 * is never returned by IAM, so callers show such a principal by id and take
 * its id by direct entry.
 */
export function useOrganizationUsers(apiClients: ApiClients): { users: OrganizationUser[]; isPending: boolean } {
  const { organizationId } = useCurrentOrganization();
  const { data, isPending } = useQuery({
    queryKey: ["organization-users", organizationId],
    queryFn: async () =>
      await apiClients.iamAdmin.listUsers({ organizationId, pageSize: ORGANIZATION_USERS_PAGE_SIZE }),
    enabled: organizationId !== "",
  });
  // Memoized: callers use `users` as an effect dependency, so a fresh array
  // each render would re-run that effect forever.
  const users = useMemo(() => (data?.users ?? []).map((user) => ({ id: user.userId, email: user.email })), [data]);
  return {
    users,
    // A disabled query (no organization selected) stays pending forever;
    // there is nothing to wait for then.
    isPending: organizationId !== "" && isPending,
  };
}
