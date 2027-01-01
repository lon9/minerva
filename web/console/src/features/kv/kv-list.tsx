import {
  type ApiClients,
  getErrorMessage,
  type KVEvictionPolicy,
  type KVPlan,
  type KVStore,
} from "@minerva/api-client";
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
import { EvictionField, PlanField } from "./kv-fields";
import { KVStatusBadge } from "./kv-status";
import {
  DEFAULT_EVICTION,
  DEFAULT_PLAN,
  endpointLabel,
  evictionKey,
  isInFlight,
  phaseKey,
  planLabel,
  statusProblem,
} from "./model";

// The filter groups KVStores by the label the status badge shows.
const STATUS_KEYS = ["provisioning", "updating", "ready", "stopped", "failed", "deleting", "pending"] as const;

// The first CreateKVStore in an Environment answers UNAVAILABLE until the
// Orchestrator has created its Namespace, which takes a few seconds.
const CREATE_RETRY = { attempts: 8, delayMs: 250 };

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

export function KVList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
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
  const [plan, setPlan] = useState<KVPlan>(DEFAULT_PLAN);
  const [evictionPolicy, setEvictionPolicy] = useState<KVEvictionPolicy>(DEFAULT_EVICTION);
  const [createError, setCreateError] = useState("");
  const tableLabels = useTableLabels(t("kv.filter"));

  const storesQuery = useQuery({
    queryKey: ["kv-stores", projectId, environmentId],
    queryFn: async () => await apiClients.kvAdmin.listKVStores({ projectId, environmentId }),
  });
  useLiveRefetch(storesQuery, {
    isPending: (data) => data.kvStores.some(isInFlight),
    notificationKeys: ["kv_store_id"],
  });
  const stores: readonly KVStore[] = storesQuery.data?.kvStores ?? [];

  const detailPath = (store: KVStore): string =>
    paths.environment(`kv/${formatScopedParam(store.displayName, store.kvStoreId)}`);

  const createMutation = useMutation({
    mutationFn: async () =>
      await retryOnUnavailable(
        () => apiClients.kvAdmin.createKVStore({ projectId, environmentId, name, displayName, plan, evictionPolicy }),
        CREATE_RETRY,
      ),
    onSuccess: (created) => {
      setCreateOpen(false);
      toast({ title: t("kv.created") });
      void queryClient.invalidateQueries({ queryKey: ["kv-stores"] });
      navigate(detailPath(created));
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("kv.createFailed"))),
  });

  const handleCreateOpenChange = (open: boolean): void => {
    setCreateOpen(open);
    if (open) {
      setDisplayName("");
      setName("");
      setPlan(DEFAULT_PLAN);
      setEvictionPolicy(DEFAULT_EVICTION);
      setCreateError("");
    }
  };

  const handleCreate = (e: React.FormEvent): void => {
    e.preventDefault();
    setCreateError("");
    createMutation.mutate();
  };

  const facets: readonly DataTableFacet<KVStore>[] = [
    {
      id: "status",
      label: t("kv.columns.status"),
      allLabel: t("table.allStatuses"),
      options: STATUS_KEYS.map((key) => ({ value: key, label: t(`kv.phase.${key}`) })),
      value: (row) => phaseKey(row.status?.phase, row.status?.reason).replace("kv.phase.", ""),
    },
  ];

  const columns: readonly DataTableColumn<KVStore>[] = [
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
      header: t("kv.columns.status"),
      cell: (row) => (
        <div className="grid gap-1">
          <KVStatusBadge store={row} />
          {statusProblem(row) !== "" ? <span className="text-xs text-warning">{statusProblem(row)}</span> : null}
        </div>
      ),
    },
    { id: "plan", header: t("kv.columns.plan"), cell: (row) => planLabel(row.plan) },
    {
      id: "eviction",
      header: t("kv.columns.eviction"),
      cell: (row) => t(`kv.eviction.${evictionKey(row.evictionPolicy)}`),
    },
    {
      id: "endpoint",
      header: t("kv.columns.endpoint"),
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
        title={t("kv.title")}
        description={t("kv.description")}
        actions={<Button onClick={() => handleCreateOpenChange(true)}>{t("kv.create")}</Button>}
      />

      <Dialog open={createOpen} onOpenChange={handleCreateOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <form onSubmit={handleCreate} className="grid gap-4">
            <DialogHeader>
              <DialogTitle>{t("kv.create")}</DialogTitle>
            </DialogHeader>
            <p className="text-sm text-warning">{t("kv.volatileNotice")}</p>
            <FormField label={t("kv.nameLabel")}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  autoComplete="off"
                />
              )}
            </FormField>
            <FormField label={t("kv.uniqueNameLabel")} hint={t("kv.uniqueNameHint")} error={createError}>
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
            <EvictionField policy={evictionPolicy} onChange={setEvictionPolicy} />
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

      {storesQuery.isError ? (
        <LoadError title={t("kv.loadFailed")} error={storesQuery.error} onRetry={() => storesQuery.refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={stores}
          ariaLabel={t("kv.title")}
          getRowId={(row) => row.kvStoreId}
          labels={tableLabels}
          filterText={(row) => row.displayName}
          query={query}
          onQueryChange={setQuery}
          facets={facets}
          filterValues={facetValues}
          onFilterValuesChange={setFacetValues}
          loading={storesQuery.isPending}
          emptyState={
            <EmptyState
              title={t("kv.empty")}
              description={t("kv.emptyDescription")}
              action={<Button onClick={() => handleCreateOpenChange(true)}>{t("kv.create")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
