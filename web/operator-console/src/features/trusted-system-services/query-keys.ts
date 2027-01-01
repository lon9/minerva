// Shared React Query keys for this feature - the create/register dialogs invalidate
// these on success so the list picks up the change without a manual refresh.
export const INTERNAL_SERVICE_ACCOUNTS_QUERY_KEY = ["internal-service-accounts"];
export const TRUSTED_SYSTEM_SERVICES_QUERY_KEY = ["trusted-system-services"];
