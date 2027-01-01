export const serviceAccountsQueryKey = (projectId: string): readonly unknown[] => ["service-accounts", projectId];
export const workloadBindingsQueryKey = (projectId: string, serviceAccountId: string): readonly unknown[] => [
  "workload-identity-bindings",
  projectId,
  serviceAccountId,
];
