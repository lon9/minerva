import { type ApiClients, type Database, DatabasePlan, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useFacetParams, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  CopyButton,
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
  Select,
  tableLinkClassName,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useLiveRefetch } from "../../lib/live-refetch";
import { retryOnUnavailable } from "../../lib/retry-on-unavailable";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { CheckboxField, PlanField, StorageField } from "./database-plan-fields";
import { DatabaseStatusBadge, problemClassName, statusProblem } from "./database-status";
import {
  DEFAULT_POSTGRES_VERSION,
  endpointLabel,
  isInFlight,
  POSTGRES_VERSIONS,
  phaseKey,
  planLabel,
  planMaxStorageGb,
  VECTOR_EXTENSION,
} from "./model";

// The filter groups Databases by the label the status badge shows.
const STATUS_KEYS = ["provisioning", "updating", "ready", "stopped", "failed", "deleting", "pending"] as const;

// The first CreateDatabase in an Environment answers UNAVAILABLE until the
// Orchestrator has created its Namespace, which takes a few seconds.
const CREATE_RETRY = { attempts: 8, delayMs: 250 };

const VERSION_OPTIONS = POSTGRES_VERSIONS.map((version) => ({ value: version, label: version }));

function EndpointCell({ endpoint }: { endpoint: string }) {
  if (endpoint === "") return null;
  return (
    <span className="inline-flex items-center gap-1">
      <span title={endpoint} className="max-w-[16rem] truncate font-mono text-xs">
        {endpoint}
      </span>
      <CopyButton value={endpoint} className="size-6" />
    </span>
  );
}

export function DatabaseList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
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
  const [plan, setPlan] = useState<DatabasePlan>(DatabasePlan.NANO);
  const [storage, setStorage] = useState("");
  const [version, setVersion] = useState<string>(DEFAULT_POSTGRES_VERSION);
  const [highAvailability, setHighAvailability] = useState(false);
  const [deletionProtection, setDeletionProtection] = useState(true);
  const [vector, setVector] = useState(false);
  const [createError, setCreateError] = useState("");
  const tableLabels = useTableLabels(t("databases.filter"));

  const databasesQuery = useQuery({
    queryKey: ["databases", projectId, environmentId],
    queryFn: async () => await apiClients.databaseAdmin.listDatabases({ projectId, environmentId }),
  });
  const limitsQuery = useQuery({
    // Under the same key prefix, so creating or deleting a Database refreshes it.
    queryKey: ["databases", projectId, "limits"],
    queryFn: async () => await apiClients.databaseAdmin.getLimits({ projectId }),
  });
  const limitOf = (resource: string) => limitsQuery.data?.limits.find((l) => l.resource === resource);
  const countLimit = limitOf("databases");
  const storageLimit = limitOf("database_storage_gb");
  useLiveRefetch(databasesQuery, {
    isPending: (data) => data.databases.some(isInFlight),
    notificationKeys: ["database_id"],
  });
  const databases: readonly Database[] = databasesQuery.data?.databases ?? [];

  const detailPath = (db: Database): string =>
    paths.environment(`databases/${formatScopedParam(db.displayName, db.databaseId)}`);

  const storageGb = Number(storage);
  const planCap = planMaxStorageGb(plan);
  const storageValid = Number.isInteger(storageGb) && storageGb >= 1 && storageGb <= planCap;

  const createMutation = useMutation({
    mutationFn: async () =>
      await retryOnUnavailable(
        () =>
          apiClients.databaseAdmin.createDatabase({
            projectId,
            environmentId,
            name,
            displayName,
            plan,
            storageGb,
            version,
            highAvailability,
            deletionProtection,
            extensions: vector ? [VECTOR_EXTENSION] : [],
          }),
        CREATE_RETRY,
      ),
    onSuccess: (created) => {
      setCreateOpen(false);
      toast({ title: t("databases.created") });
      void queryClient.invalidateQueries({ queryKey: ["databases"] });
      navigate(detailPath(created));
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("databases.createFailed"))),
  });

  const handleCreateOpenChange = (open: boolean): void => {
    setCreateOpen(open);
    if (open) {
      setDisplayName("");
      setName("");
      setPlan(DatabasePlan.NANO);
      setStorage("");
      setVersion(DEFAULT_POSTGRES_VERSION);
      setHighAvailability(false);
      setDeletionProtection(true);
      setVector(false);
      setCreateError("");
    }
  };

  const handleCreate = (e: React.FormEvent): void => {
    e.preventDefault();
    setCreateError("");
    createMutation.mutate();
  };

  const facets: readonly DataTableFacet<Database>[] = [
    {
      id: "status",
      label: t("databases.columns.status"),
      allLabel: t("table.allStatuses"),
      options: STATUS_KEYS.map((key) => ({ value: key, label: t(`databases.phase.${key}`) })),
      value: (row) => phaseKey(row.status?.phase, row.status?.reason).replace("databases.phase.", ""),
    },
  ];

  const columns: readonly DataTableColumn<Database>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => row.displayName,
      cell: (row) => (
        <span className="inline-flex flex-wrap items-center gap-2">
          <Link to={detailPath(row)} className={tableLinkClassName}>
            {row.displayName}
          </Link>
          {row.highAvailability ? (
            <span className="rounded bg-muted px-1 text-xs">{t("databases.badge.ha")}</span>
          ) : null}
          {row.deletionProtection ? (
            <span className="text-xs text-muted-foreground">{t("databases.badge.protected")}</span>
          ) : null}
        </span>
      ),
    },
    {
      id: "status",
      header: t("databases.columns.status"),
      cell: (row) => (
        <div className="grid gap-1">
          <DatabaseStatusBadge db={row} />
          {statusProblem(row) !== "" ? (
            <span className={`text-xs ${problemClassName(row)}`}>{statusProblem(row)}</span>
          ) : null}
        </div>
      ),
    },
    { id: "plan", header: t("databases.columns.plan"), cell: (row) => planLabel(row.plan) },
    {
      id: "storage",
      header: t("databases.columns.storage"),
      cell: (row) => t("databases.storageValue", { gb: row.storageGb }),
    },
    { id: "version", header: t("databases.columns.version"), cell: (row) => row.version },
    {
      id: "endpoint",
      header: t("databases.columns.endpoint"),
      cell: (row) => <EndpointCell endpoint={endpointLabel(row)} />,
    },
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
        title={t("databases.title")}
        description={
          <>
            {t("databases.description")}
            {countLimit && storageLimit && (
              <span className="block">
                {t("databases.limit", {
                  used: countLimit.used,
                  limit: countLimit.limit,
                  usedGb: storageLimit.used,
                  limitGb: storageLimit.limit,
                })}
              </span>
            )}
          </>
        }
        actions={<Button onClick={() => handleCreateOpenChange(true)}>{t("databases.create")}</Button>}
      />

      <Dialog open={createOpen} onOpenChange={handleCreateOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <form onSubmit={handleCreate} className="grid gap-4">
            <DialogHeader>
              <DialogTitle>{t("databases.create")}</DialogTitle>
            </DialogHeader>
            <FormField label={t("databases.nameLabel")}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  autoComplete="off"
                />
              )}
            </FormField>
            <FormField label={t("databases.uniqueNameLabel")} hint={t("databases.uniqueNameHint")} error={createError}>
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
            <PlanField plan={plan} onChange={setPlan} />
            <StorageField
              value={storage}
              onChange={setStorage}
              hint={t("databases.storageHint", { max: planCap })}
              error={
                storage !== "" && !storageValid
                  ? t("databases.settings.storageProblem.cap", { max: planCap })
                  : undefined
              }
            />
            <FormField label={t("databases.versionLabel")}>
              {(controlProps) => (
                <Select {...controlProps} options={VERSION_OPTIONS} value={version} onValueChange={setVersion} />
              )}
            </FormField>
            <div className="grid gap-2">
              <CheckboxField
                label={t("databases.highAvailability")}
                checked={highAvailability}
                onChange={setHighAvailability}
              />
              <CheckboxField
                label={t("databases.deletionProtection")}
                checked={deletionProtection}
                onChange={setDeletionProtection}
              />
              <CheckboxField label={t("databases.vectorExtension")} checked={vector} onChange={setVector} />
            </div>
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => handleCreateOpenChange(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={!displayName || !name || !storageValid || createMutation.isPending}>
                {t("common.create")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      {databasesQuery.isError ? (
        <LoadError
          title={t("databases.loadFailed")}
          error={databasesQuery.error}
          onRetry={() => databasesQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={databases}
          ariaLabel={t("databases.title")}
          getRowId={(row) => row.databaseId}
          labels={tableLabels}
          filterText={(row) => row.displayName}
          query={query}
          onQueryChange={setQuery}
          facets={facets}
          filterValues={facetValues}
          onFilterValuesChange={setFacetValues}
          loading={databasesQuery.isPending}
          emptyState={
            <EmptyState
              title={t("databases.empty")}
              description={t("databases.emptyDescription")}
              action={<Button onClick={() => handleCreateOpenChange(true)}>{t("databases.create")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
