import { type ApiClients, type Application, ApplicationAuth, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useFacetParams, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  DataTable,
  type DataTableColumn,
  type DataTableFacet,
  EmptyState,
  FormDialog,
  FormField,
  Input,
  PageHeader,
  Select,
  tableLinkClassName,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { HostnameLink } from "../../lib/hostname-link";
import { useLiveRefetch } from "../../lib/live-refetch";
import { retryOnUnavailable } from "../../lib/retry-on-unavailable";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { APPLICATION_STATES, ApplicationStatusBadge, applicationState, isProvisioning } from "./application-status";
import { accessShortKey, useAccessOptions } from "./use-access-options";

// The first CreateApplication in an Environment answers UNAVAILABLE until the
// Orchestrator has created its Namespace, which takes a few seconds.
const CREATE_RETRY = { attempts: 8, delayMs: 250 };

interface ApplicationListProps {
  apiClients: ApiClients;
}

export function ApplicationList({ apiClients }: ApplicationListProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { projectId, environmentId } = useCurrentProject();
  const paths = useScopePaths();
  const accessOptions = useAccessOptions();
  const [query, setQuery] = useQueryParam("q");
  const [facetValues, setFacetValues] = useFacetParams(["status"]);
  // The dashboard onboarding step links here with ?create=1 to open the dialog directly.
  const [searchParams] = useSearchParams();
  const [createOpen, setCreateOpen] = useState(() => searchParams.get("create") === "1");
  const [displayName, setDisplayName] = useState("");
  const [name, setName] = useState("");
  const [accessAuth, setAccessAuth] = useState(String(ApplicationAuth.IAM));
  const [createError, setCreateError] = useState("");
  const tableLabels = useTableLabels(t("applications.filter"));

  const applicationsQuery = useQuery({
    queryKey: ["applications", projectId, environmentId],
    queryFn: async () => await apiClients.applicationAdmin.listApplications({ projectId, environmentId }),
  });
  useLiveRefetch(applicationsQuery, {
    isPending: (data) => data.applications.some(isProvisioning),
    notificationKeys: ["application_id"],
  });
  const applications: readonly Application[] = applicationsQuery.data?.applications ?? [];

  const detailPath = (app: Application): string =>
    paths.environment(`applications/${formatScopedParam(app.displayName, app.applicationId)}`);

  const createMutation = useMutation({
    mutationFn: async () =>
      await retryOnUnavailable(
        () =>
          apiClients.applicationAdmin.createApplication({
            projectId,
            environmentId,
            name,
            displayName,
            accessAuth: Number(accessAuth) as ApplicationAuth,
          }),
        CREATE_RETRY,
      ),
    onSuccess: (created) => {
      setCreateOpen(false);
      toast({ title: t("applications.created") });
      void queryClient.invalidateQueries({ queryKey: ["applications"] });
      navigate(detailPath(created));
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("applications.createFailed"))),
  });

  const handleCreateOpenChange = (open: boolean): void => {
    setCreateOpen(open);
    if (open) {
      setDisplayName("");
      setName("");
      setAccessAuth(String(ApplicationAuth.IAM));
      setCreateError("");
    }
  };

  const handleCreate = (): void => {
    setCreateError("");
    createMutation.mutate();
  };

  const facets: readonly DataTableFacet<Application>[] = [
    {
      id: "status",
      label: t("applications.columns.status"),
      allLabel: t("table.allStatuses"),
      options: APPLICATION_STATES.map((state) => ({ value: state, label: t(`applications.state.${state}`) })),
      value: applicationState,
    },
  ];

  const columns: readonly DataTableColumn<Application>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => row.displayName,
      cell: (row) => (
        <Link to={detailPath(row)} className={tableLinkClassName}>
          {row.displayName}
        </Link>
      ),
    },
    {
      id: "status",
      header: t("applications.columns.status"),
      cell: (row) => <ApplicationStatusBadge application={row} />,
    },
    { id: "url", header: t("applications.columns.url"), cell: (row) => <HostnameLink hostname={row.hostname} /> },
    { id: "access", header: t("applications.columns.access"), cell: (row) => t(accessShortKey(row.accessAuth)) },
    { id: "ready", header: t("applications.columns.ready"), cell: (row) => row.readyReplicas },
    {
      id: "created",
      header: t("common.created"),
      sortValue: (row) => Number(row.createTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.createTime} />,
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("applications.title")}
        description={t("applications.description")}
        actions={<Button onClick={() => handleCreateOpenChange(true)}>{t("applications.create")}</Button>}
      />

      <FormDialog
        open={createOpen}
        onOpenChange={handleCreateOpenChange}
        title={t("applications.create")}
        error={createError}
        onSubmit={handleCreate}
        submitLabel={t("common.create")}
        cancelLabel={t("common.cancel")}
        closeLabel={t("common.close")}
        pending={createMutation.isPending}
        submitDisabled={!displayName || !name}
      >
        <FormField label={t("applications.nameLabel")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              autoComplete="off"
            />
          )}
        </FormField>
        <FormField label={t("applications.uniqueNameLabel")} hint={t("applications.uniqueNameHint")}>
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
        <FormField label={t("applications.accessLabel")}>
          {(controlProps) => (
            <Select {...controlProps} options={accessOptions} value={accessAuth} onValueChange={setAccessAuth} />
          )}
        </FormField>
      </FormDialog>

      {applicationsQuery.isError ? (
        <LoadError
          title={t("applications.loadFailed")}
          error={applicationsQuery.error}
          onRetry={() => applicationsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={applications}
          ariaLabel={t("applications.title")}
          getRowId={(row) => row.applicationId}
          labels={tableLabels}
          filterText={(row) => row.displayName}
          query={query}
          onQueryChange={setQuery}
          facets={facets}
          filterValues={facetValues}
          onFilterValuesChange={setFacetValues}
          loading={applicationsQuery.isPending}
          emptyState={
            <EmptyState
              title={t("applications.empty")}
              description={t("applications.emptyDescription")}
              action={<Button onClick={() => handleCreateOpenChange(true)}>{t("applications.create")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
