import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  EmptyState,
  FormField,
  Select,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { workloadBindingsQueryKey } from "./service-account-model";

type WorkloadKind = "application" | "function" | "job";
type BindingRow = { workloadIdentityBindingId: string; subject: string };

// Radix Select cannot hold an empty value, so "nothing chosen" is a sentinel.
const NONE = "__none__";

// The server takes exactly one of applicationId, functionId and jobId.
function workloadIdField(
  kind: WorkloadKind,
  id: string,
): { applicationId: string } | { functionId: string } | { jobId: string } {
  if (kind === "function") return { functionId: id };
  if (kind === "job") return { jobId: id };
  return { applicationId: id };
}

interface WorkloadIdentityBindingsProps {
  apiClients: ApiClients;
  projectId: string;
  serviceAccountId: string;
}

// Lets a Project admin bind an Application's or Function's workload identity to
// a ServiceAccount. The subject is built server-side from environment and
// application/function IDs; the roles come from ordinary RoleBindings on the
// ServiceAccount.
export function WorkloadIdentityBindings({
  apiClients,
  projectId,
  serviceAccountId,
}: WorkloadIdentityBindingsProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [selectedEnvironmentId, setSelectedEnvironmentId] = useState("");
  const [kind, setKind] = useState<WorkloadKind>("application");
  const [workloadId, setWorkloadId] = useState(NONE);
  const [toUnbind, setToUnbind] = useState<BindingRow | null>(null);
  const tableLabels = useTableLabels(t("serviceAccounts.workload.filter"));
  const bindingsKey = workloadBindingsQueryKey(projectId, serviceAccountId);

  const bindingsQuery = useQuery({
    queryKey: bindingsKey,
    queryFn: async () => await apiClients.iamAdmin.listWorkloadIdentityBindings({ projectId, serviceAccountId }),
  });
  const environmentsQuery = useQuery({
    queryKey: ["environments", projectId],
    queryFn: async () => await apiClients.projectAdmin.listEnvironments({ projectId }),
  });
  const environments = environmentsQuery.data?.environments ?? [];
  const environmentId = selectedEnvironmentId || environments[0]?.environmentId || "";

  const applicationsQuery = useQuery({
    queryKey: ["applications", projectId, environmentId],
    queryFn: async () => await apiClients.applicationAdmin.listApplications({ projectId, environmentId }),
    enabled: environmentId !== "" && kind === "application",
  });
  const functionsQuery = useQuery({
    queryKey: ["functions", projectId, environmentId],
    queryFn: async () => await apiClients.functionAdmin.listFunctions({ projectId, environmentId }),
    enabled: environmentId !== "" && kind === "function",
  });
  const jobsQuery = useQuery({
    queryKey: ["jobs", projectId, environmentId],
    queryFn: async () => await apiClients.jobAdmin.listJobs({ projectId, environmentId }),
    enabled: environmentId !== "" && kind === "job",
  });
  const workloadOptions = {
    application: (applicationsQuery.data?.applications ?? []).map((app) => ({
      value: app.applicationId,
      label: app.displayName,
    })),
    function: (functionsQuery.data?.functions ?? []).map((fn) => ({
      value: fn.functionId,
      label: fn.settings?.displayName || fn.name,
    })),
    job: (jobsQuery.data?.jobs ?? []).map((job) => ({
      value: job.jobId,
      label: job.settings?.displayName || job.name,
    })),
  }[kind];

  const refresh = (): Promise<void> => queryClient.invalidateQueries({ queryKey: bindingsKey });

  // UI-side error handling only surfaces the server's decision; CheckPermission
  // on the server is the sole authorization check (web-console-design.md 9章).
  const createMutation = useMutation({
    mutationFn: async () =>
      await apiClients.iamAdmin.createWorkloadIdentityBinding({
        projectId,
        serviceAccountId,
        environmentId,
        ...workloadIdField(kind, workloadId),
      }),
    onSuccess: () => {
      setWorkloadId(NONE);
      toast({ title: t("serviceAccounts.workload.bound") });
      return refresh();
    },
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("serviceAccounts.workload.bindFailed")), variant: "destructive" }),
  });

  const deleteMutation = useMutation({
    mutationFn: async (bindingId: string) =>
      await apiClients.iamAdmin.deleteWorkloadIdentityBinding({ workloadIdentityBindingId: bindingId }),
    onSuccess: () => {
      toast({ title: t("serviceAccounts.workload.unbound") });
      return refresh();
    },
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("serviceAccounts.workload.unbindFailed")), variant: "destructive" }),
    onSettled: () => setToUnbind(null),
  });

  const bindings: readonly BindingRow[] = bindingsQuery.data?.bindings ?? [];
  const columns: readonly DataTableColumn<BindingRow>[] = [
    {
      id: "subject",
      header: t("serviceAccounts.workload.subject"),
      sortValue: (row) => row.subject,
      cell: (row) => row.subject,
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <Button size="sm" variant="outline" disabled={deleteMutation.isPending} onClick={() => setToUnbind(row)}>
          {t("serviceAccounts.workload.unbind")}
        </Button>
      ),
    },
  ];

  return (
    <div className="grid gap-4">
      <form
        className="grid max-w-md gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          createMutation.mutate();
        }}
      >
        <FormField label={t("serviceAccounts.workload.environment")}>
          {({ id }) => (
            <Select
              id={id}
              value={environmentId}
              onValueChange={(value) => {
                setSelectedEnvironmentId(value);
                setWorkloadId(NONE);
              }}
              options={environments.map((env) => ({ value: env.environmentId, label: env.name }))}
            />
          )}
        </FormField>
        <FormField label={t("serviceAccounts.workload.kind")}>
          {({ id }) => (
            <Select
              id={id}
              value={kind}
              onValueChange={(value) => {
                setKind(value as WorkloadKind);
                setWorkloadId(NONE);
              }}
              options={[
                { value: "application", label: t("serviceAccounts.workload.application") },
                { value: "function", label: t("serviceAccounts.workload.function") },
                { value: "job", label: t("serviceAccounts.workload.job") },
              ]}
            />
          )}
        </FormField>
        <FormField label={t(`serviceAccounts.workload.${kind}`)}>
          {({ id }) => (
            <Select
              id={id}
              value={workloadId}
              onValueChange={setWorkloadId}
              options={[{ value: NONE, label: t("serviceAccounts.workload.choose") }, ...workloadOptions]}
            />
          )}
        </FormField>
        <div>
          <Button type="submit" disabled={environmentId === "" || workloadId === NONE || createMutation.isPending}>
            {t("serviceAccounts.workload.bind")}
          </Button>
        </div>
      </form>

      {bindingsQuery.isError ? (
        <LoadError
          title={t("serviceAccounts.workload.loadFailed")}
          error={bindingsQuery.error}
          onRetry={() => bindingsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={bindings}
          getRowId={(row) => row.workloadIdentityBindingId}
          labels={tableLabels}
          filterText={(row) => row.subject}
          loading={bindingsQuery.isPending}
          emptyState={<EmptyState title={t("serviceAccounts.workload.empty")} />}
        />
      )}

      <ConfirmDialog
        open={toUnbind !== null}
        onOpenChange={(open) => {
          if (!open) setToUnbind(null);
        }}
        title={t("serviceAccounts.workload.unbindTitle")}
        description={t("serviceAccounts.workload.unbindDescription", { subject: toUnbind?.subject })}
        confirmLabel={t("serviceAccounts.workload.unbind")}
        cancelLabel={t("common.cancel")}
        pending={deleteMutation.isPending}
        onConfirm={() => toUnbind && deleteMutation.mutate(toUnbind.workloadIdentityBindingId)}
      />
    </div>
  );
}
