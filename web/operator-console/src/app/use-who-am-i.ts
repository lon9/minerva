import type { OperatorApiClients, WhoAmIResponse } from "@minerva/api-client";
import { type UseQueryResult, useQuery } from "@tanstack/react-query";

/**
 * Shared query for IamPlatformAdminService.WhoAmI (ADR-0023 10.7章): the
 * Operator Console login gate/UI display control. Deliberately callable by
 * a non-operator too - the RPC itself never denies this call, it just
 * reports is_operator: false. Exported so RequireOperator and any page that
 * needs "am I this request's own requester" (the access-request queue's
 * withdraw button) share one cached result instead of re-fetching.
 */
export function useWhoAmI(apiClients: OperatorApiClients): UseQueryResult<WhoAmIResponse> {
  return useQuery({
    queryKey: ["whoAmI"],
    queryFn: () => apiClients.iamPlatformAdmin.whoAmI({}),
  });
}
