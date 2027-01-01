import { type ApiClients, FunctionAuth, type Function as FunctionResource, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useFacetParams, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  DataTable,
  type DataTableColumn,
  type DataTableFacet,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  EmptyState,
  FormField,
  Input,
  PageHeader,
  tableLinkClassName,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { HostnameLink } from "../../lib/hostname-link";
import { useLiveRefetch } from "../../lib/live-refetch";
import { retryOnUnavailable } from "../../lib/retry-on-unavailable";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { authShortKey, displayNameOf } from "./function-model";
import { FUNCTION_STATES, FunctionStatusBadge, functionState, isProvisioning } from "./function-status";

// The first CreateFunction in an Environment answers UNAVAILABLE until the
// Orchestrator has created its Namespace, which takes a few seconds.
const CREATE_RETRY = { attempts: 8, delayMs: 250 };

export function FunctionList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { projectId, environmentId } = useCurrentProject();
  const paths = useScopePaths();
  const [query, setQuery] = useQueryParam("q");
  const [facetValues, setFacetValues] = useFacetParams(["status"]);
  const [createOpen, setCreateOpen] = useState(false);
  const [displayName, setDisplayName] = useState("");
  const [name, setName] = useState("");
  const [createError, setCreateError] = useState("");
  const tableLabels = useTableLabels(t("functions.filter"));

  const functionsQuery = useQuery({
    queryKey: ["functions", projectId, environmentId],
    queryFn: async () => await apiClients.functionAdmin.listFunctions({ projectId, environmentId }),
  });
  useLiveRefetch(functionsQuery, {
    isPending: (data) => data.functions.some(isProvisioning),
    notificationKeys: ["function_id"],
  });
  const functions: readonly FunctionResource[] = functionsQuery.data?.functions ?? [];

  const detailPath = (fn: FunctionResource): string =>
    paths.environment(`functions/${formatScopedParam(displayNameOf(fn), fn.functionId)}`);

  const createMutation = useMutation({
    mutationFn: async () =>
      await retryOnUnavailable(
        () => apiClients.functionAdmin.createFunction({ projectId, environmentId, name, settings: { displayName } }),
        CREATE_RETRY,
      ),
    onSuccess: (created) => {
      setCreateOpen(false);
      toast({ title: t("functions.created") });
      void queryClient.invalidateQueries({ queryKey: ["functions"] });
      navigate(detailPath(created));
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("functions.createFailed"))),
  });

  const handleCreateOpenChange = (open: boolean): void => {
    setCreateOpen(open);
    if (open) {
      setDisplayName("");
      setName("");
      setCreateError("");
    }
  };

  const handleCreate = (e: React.FormEvent): void => {
    e.preventDefault();
    setCreateError("");
    createMutation.mutate();
  };

  const facets: readonly DataTableFacet<FunctionResource>[] = [
    {
      id: "status",
      label: t("functions.columns.status"),
      allLabel: t("table.allStatuses"),
      options: FUNCTION_STATES.map((state) => ({ value: state, label: t(`functions.state.${state}`) })),
      value: functionState,
    },
  ];

  const columns: readonly DataTableColumn<FunctionResource>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: displayNameOf,
      cell: (row) => (
        <Link to={detailPath(row)} className={tableLinkClassName}>
          {displayNameOf(row)}
        </Link>
      ),
    },
    { id: "status", header: t("functions.columns.status"), cell: (row) => <FunctionStatusBadge fn={row} /> },
    { id: "url", header: t("functions.columns.url"), cell: (row) => <HostnameLink hostname={row.hostname} /> },
    {
      id: "created",
      header: t("common.created"),
      sortValue: (row) => Number(row.createTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.createTime} />,
    },
    {
      id: "invocation",
      header: t("functions.columns.invocation"),
      cell: (row) => t(authShortKey(row.settings?.invocationAuth ?? FunctionAuth.IAM)),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("functions.title")}
        description={t("functions.description")}
        actions={<Button onClick={() => handleCreateOpenChange(true)}>{t("functions.create")}</Button>}
      />

      <Dialog open={createOpen} onOpenChange={handleCreateOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <form onSubmit={handleCreate} className="grid gap-4">
            <DialogHeader>
              <DialogTitle>{t("functions.create")}</DialogTitle>
            </DialogHeader>
            <FormField label={t("functions.nameLabel")} error={createError}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  autoComplete="off"
                />
              )}
            </FormField>
            <FormField label={t("functions.uniqueNameLabel")} hint={t("functions.uniqueNameHint")}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  autoComplete="off"
                  required
                />
              )}
            </FormField>
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => handleCreateOpenChange(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={!displayName || !name || createMutation.isPending}>
                {t("common.create")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      {functionsQuery.isError ? (
        <LoadError
          title={t("functions.loadFailed")}
          error={functionsQuery.error}
          onRetry={() => functionsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={functions}
          getRowId={(row) => row.functionId}
          labels={tableLabels}
          filterText={displayNameOf}
          query={query}
          onQueryChange={setQuery}
          facets={facets}
          filterValues={facetValues}
          onFilterValuesChange={setFacetValues}
          loading={functionsQuery.isPending}
          emptyState={
            <EmptyState
              title={t("functions.empty")}
              description={t("functions.emptyDescription")}
              action={<Button onClick={() => handleCreateOpenChange(true)}>{t("functions.create")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
