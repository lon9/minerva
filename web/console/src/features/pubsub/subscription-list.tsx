import { type ApiClients, getErrorMessage, type Subscription } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useFacetParams, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  type DataTableFacet,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DropdownMenuItem,
  EmptyState,
  FormField,
  Input,
  RowActions,
  Select,
  StatusBadge,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { ManagedBy } from "../../lib/managed-by";
import {
  isDeleting,
  limitsQueryKey,
  listAllSubscriptions,
  listAllTopics,
  STATE_FILTERS,
  stateKey,
  stateTone,
  subscriptionsQueryKey,
  topicsQueryKey,
} from "./pubsub-model";
import { SubscriptionEditDialog } from "./subscription-edit-dialog";

export function SubscriptionList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const [query, setQuery] = useQueryParam("q");
  const [facetValues, setFacetValues] = useFacetParams(["state"]);
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [topicId, setTopicId] = useState("");
  const [createError, setCreateError] = useState("");
  const [subscriptionToDelete, setSubscriptionToDelete] = useState<Subscription | null>(null);
  const [subscriptionToEdit, setSubscriptionToEdit] = useState<Subscription | null>(null);
  const tableLabels = useTableLabels(t("pubsub.subscriptions.filter"));

  const subscriptionsQuery = useQuery({
    queryKey: subscriptionsQueryKey(projectId),
    queryFn: async () => await listAllSubscriptions(apiClients, projectId),
    enabled: projectId !== "",
  });
  const topicsQuery = useQuery({
    queryKey: topicsQueryKey(projectId),
    queryFn: async () => await listAllTopics(apiClients, projectId),
    enabled: projectId !== "",
  });
  const subscriptions: readonly Subscription[] = subscriptionsQuery.data ?? [];
  const topicNames = new Map((topicsQuery.data ?? []).map((topic) => [topic.topicId, topic.name]));
  const topicOptions = (topicsQuery.data ?? [])
    .filter((topic) => !isDeleting(topic.status))
    .map((topic) => ({ value: topic.topicId, label: topic.name }));

  const refresh = (): void => {
    void queryClient.invalidateQueries({ queryKey: subscriptionsQueryKey(projectId) });
    void queryClient.invalidateQueries({ queryKey: limitsQueryKey(projectId) });
  };

  const createMutation = useMutation({
    mutationFn: async () => await apiClients.pubsub.createSubscription({ projectId, topicId, name: name.trim() }),
    onSuccess: () => {
      setCreateOpen(false);
      toast({ title: t("pubsub.subscriptions.created") });
      refresh();
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("pubsub.subscriptions.createFailed"))),
  });

  const deleteMutation = useMutation({
    mutationFn: async (subscriptionId: string) =>
      await apiClients.pubsub.deleteSubscription({ projectId, subscriptionId }),
    onSuccess: () => {
      setSubscriptionToDelete(null);
      toast({ title: t("pubsub.subscriptions.deleted") });
      refresh();
    },
    onError: (error) => {
      setSubscriptionToDelete(null);
      toast({ title: getErrorMessage(error, t("pubsub.subscriptions.deleteFailed")), variant: "destructive" });
    },
  });

  const handleCreateOpenChange = (open: boolean): void => {
    setCreateOpen(open);
    if (open) {
      setName("");
      setTopicId("");
      setCreateError("");
    }
  };

  const handleCreate = (e: React.FormEvent): void => {
    e.preventDefault();
    setCreateError("");
    createMutation.mutate();
  };

  const facets: readonly DataTableFacet<Subscription>[] = [
    {
      id: "state",
      label: t("pubsub.columns.state"),
      allLabel: t("table.allStatuses"),
      options: STATE_FILTERS.map((state) => ({ value: state, label: t(`pubsub.state.${state}`) })),
      value: (row) => stateKey(row.status),
    },
  ];

  const columns: readonly DataTableColumn<Subscription>[] = [
    { id: "name", header: t("common.name"), sortValue: (row) => row.name, cell: (row) => row.name },
    {
      id: "topic",
      header: t("pubsub.subscriptions.columns.topic"),
      sortValue: (row) => topicNames.get(row.topicId) ?? row.topicId,
      cell: (row) => topicNames.get(row.topicId) ?? row.topicId,
    },
    {
      id: "state",
      header: t("pubsub.columns.state"),
      sortValue: (row) => stateKey(row.status),
      cell: (row) => (
        <StatusBadge tone={stateTone(row.status)}>{t(`pubsub.state.${stateKey(row.status)}`)}</StatusBadge>
      ),
    },
    {
      id: "ackWait",
      header: t("pubsub.subscriptions.columns.ackWait"),
      cell: (row) => t("pubsub.subscriptions.seconds", { count: Number(row.ackWaitSeconds) }),
    },
    { id: "maxDeliver", header: t("pubsub.subscriptions.columns.maxDeliver"), cell: (row) => row.maxDeliver },
    {
      id: "managedBy",
      header: t("common.managedBy"),
      cell: (row) => <ManagedBy labels={row.labels} />,
    },
    {
      id: "created",
      header: t("common.created"),
      sortValue: (row) => Number(row.createTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.createTime} />,
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <RowActions label={t("common.actionsFor", { name: row.name })}>
          <DropdownMenuItem disabled={isDeleting(row.status)} onSelect={() => setSubscriptionToEdit(row)}>
            {t("common.edit")}
          </DropdownMenuItem>
          <DropdownMenuItem
            destructive
            disabled={deleteMutation.isPending || isDeleting(row.status)}
            onSelect={() => setSubscriptionToDelete(row)}
          >
            {t("pubsub.delete")}
          </DropdownMenuItem>
        </RowActions>
      ),
    },
  ];

  return (
    <div>
      <div className="flex justify-end pb-4">
        <Button onClick={() => handleCreateOpenChange(true)}>{t("pubsub.subscriptions.create")}</Button>
      </div>

      <Dialog open={createOpen} onOpenChange={handleCreateOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <form onSubmit={handleCreate} className="grid gap-4">
            <DialogHeader>
              <DialogTitle>{t("pubsub.subscriptions.create")}</DialogTitle>
            </DialogHeader>
            <FormField label={t("pubsub.subscriptions.topicLabel")}>
              {(controlProps) => (
                <Select
                  {...controlProps}
                  options={topicOptions}
                  value={topicId}
                  onValueChange={setTopicId}
                  placeholder={t("pubsub.subscriptions.topicPlaceholder")}
                />
              )}
            </FormField>
            <FormField label={t("pubsub.subscriptions.nameLabel")} error={createError}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={t("pubsub.subscriptions.namePlaceholder")}
                  autoComplete="off"
                />
              )}
            </FormField>
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => handleCreateOpenChange(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={name.trim() === "" || topicId === "" || createMutation.isPending}>
                {t("common.create")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <SubscriptionEditDialog
        apiClients={apiClients}
        projectId={projectId}
        subscription={subscriptionToEdit}
        onClose={() => setSubscriptionToEdit(null)}
        onSaved={() => {
          toast({ title: t("pubsub.subscriptions.updated") });
          refresh();
        }}
      />

      <ConfirmDialog
        open={subscriptionToDelete !== null}
        onOpenChange={(open) => {
          if (!open) setSubscriptionToDelete(null);
        }}
        title={t("pubsub.subscriptions.deleteTitle")}
        description={t("pubsub.subscriptions.deleteDescription", { name: subscriptionToDelete?.name })}
        confirmLabel={t("pubsub.subscriptions.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={subscriptionToDelete?.name ?? ""}
        typeToConfirmLabel={t("pubsub.subscriptions.typeToConfirm", { name: subscriptionToDelete?.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => subscriptionToDelete && deleteMutation.mutate(subscriptionToDelete.subscriptionId)}
      />

      {subscriptionsQuery.isError ? (
        <LoadError
          title={t("pubsub.subscriptions.loadFailed")}
          error={subscriptionsQuery.error}
          onRetry={() => subscriptionsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={subscriptions}
          getRowId={(row) => row.subscriptionId}
          labels={tableLabels}
          filterText={(row) => row.name}
          query={query}
          onQueryChange={setQuery}
          facets={facets}
          filterValues={facetValues}
          onFilterValuesChange={setFacetValues}
          loading={subscriptionsQuery.isPending}
          emptyState={
            <EmptyState
              title={t("pubsub.subscriptions.empty")}
              description={t("pubsub.subscriptions.emptyDescription")}
            />
          }
        />
      )}
    </div>
  );
}
