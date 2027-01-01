import { type ApiClients, getErrorMessage, type Topic } from "@minerva/api-client";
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
  StatusBadge,
  tableLinkClassName,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { ManagedBy } from "../../lib/managed-by";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import {
  formatBytes,
  isActive,
  isDeleting,
  limitsQueryKey,
  listAllTopics,
  SECONDS_PER_DAY,
  STATE_FILTERS,
  stateKey,
  stateTone,
  subscriptionsQueryKey,
  topicsQueryKey,
  usageQueryKey,
} from "./pubsub-model";
import { TopicEditDialog } from "./topic-edit-dialog";

export function TopicList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const [query, setQuery] = useQueryParam("q");
  const [facetValues, setFacetValues] = useFacetParams(["state"]);
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [createError, setCreateError] = useState("");
  const [topicToDelete, setTopicToDelete] = useState<Topic | null>(null);
  const [topicToEdit, setTopicToEdit] = useState<Topic | null>(null);
  const tableLabels = useTableLabels(t("pubsub.topics.filter"));

  const topicsQuery = useQuery({
    queryKey: topicsQueryKey(projectId),
    queryFn: async () => await listAllTopics(apiClients, projectId),
    enabled: projectId !== "",
  });
  const topics: readonly Topic[] = topicsQuery.data ?? [];

  const refresh = (): void => {
    void queryClient.invalidateQueries({ queryKey: topicsQueryKey(projectId) });
    void queryClient.invalidateQueries({ queryKey: subscriptionsQueryKey(projectId) });
    void queryClient.invalidateQueries({ queryKey: usageQueryKey(projectId) });
    void queryClient.invalidateQueries({ queryKey: limitsQueryKey(projectId) });
  };

  const createMutation = useMutation({
    mutationFn: async () => await apiClients.pubsub.createTopic({ projectId, name: name.trim() }),
    onSuccess: () => {
      setCreateOpen(false);
      toast({ title: t("pubsub.topics.created") });
      refresh();
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("pubsub.topics.createFailed"))),
  });

  const deleteMutation = useMutation({
    mutationFn: async (topicId: string) => await apiClients.pubsub.deleteTopic({ projectId, topicId }),
    onSuccess: () => {
      setTopicToDelete(null);
      toast({ title: t("pubsub.topics.deleted") });
      refresh();
    },
    onError: (error) => {
      setTopicToDelete(null);
      toast({ title: getErrorMessage(error, t("pubsub.topics.deleteFailed")), variant: "destructive" });
    },
  });

  const handleCreateOpenChange = (open: boolean): void => {
    setCreateOpen(open);
    if (open) {
      setName("");
      setCreateError("");
    }
  };

  const handleCreate = (e: React.FormEvent): void => {
    e.preventDefault();
    setCreateError("");
    createMutation.mutate();
  };

  const facets: readonly DataTableFacet<Topic>[] = [
    {
      id: "state",
      label: t("pubsub.columns.state"),
      allLabel: t("table.allStatuses"),
      options: STATE_FILTERS.map((state) => ({ value: state, label: t(`pubsub.state.${state}`) })),
      value: (row) => stateKey(row.status),
    },
  ];

  const columns: readonly DataTableColumn<Topic>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => row.name,
      cell: (row) =>
        isActive(row.status) ? (
          <Link to={`topics/${formatScopedParam(row.name, row.topicId)}`} className={tableLinkClassName}>
            {row.name}
          </Link>
        ) : (
          row.name
        ),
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
      id: "retention",
      header: t("pubsub.topics.columns.retention"),
      cell: (row) => t("pubsub.topics.days", { count: Number(row.retentionSeconds) / SECONDS_PER_DAY }),
    },
    { id: "maxBytes", header: t("pubsub.topics.columns.maxBytes"), cell: (row) => formatBytes(row.maxBytes) },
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
          <DropdownMenuItem disabled={isDeleting(row.status)} onSelect={() => setTopicToEdit(row)}>
            {t("common.edit")}
          </DropdownMenuItem>
          <DropdownMenuItem
            destructive
            disabled={deleteMutation.isPending || isDeleting(row.status)}
            onSelect={() => setTopicToDelete(row)}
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
        <Button onClick={() => handleCreateOpenChange(true)}>{t("pubsub.topics.create")}</Button>
      </div>

      <Dialog open={createOpen} onOpenChange={handleCreateOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <form onSubmit={handleCreate} className="grid gap-4">
            <DialogHeader>
              <DialogTitle>{t("pubsub.topics.create")}</DialogTitle>
            </DialogHeader>
            <FormField label={t("pubsub.topics.nameLabel")} error={createError}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={t("pubsub.topics.namePlaceholder")}
                  autoComplete="off"
                />
              )}
            </FormField>
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => handleCreateOpenChange(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={name.trim() === "" || createMutation.isPending}>
                {t("common.create")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <TopicEditDialog
        apiClients={apiClients}
        projectId={projectId}
        topic={topicToEdit}
        onClose={() => setTopicToEdit(null)}
        onSaved={() => {
          toast({ title: t("pubsub.topics.updated") });
          refresh();
        }}
      />

      <ConfirmDialog
        open={topicToDelete !== null}
        onOpenChange={(open) => {
          if (!open) setTopicToDelete(null);
        }}
        title={t("pubsub.topics.deleteTitle")}
        description={t("pubsub.topics.deleteDescription", { name: topicToDelete?.name })}
        confirmLabel={t("pubsub.topics.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={topicToDelete?.name ?? ""}
        typeToConfirmLabel={t("pubsub.topics.typeToConfirm", { name: topicToDelete?.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => topicToDelete && deleteMutation.mutate(topicToDelete.topicId)}
      />

      {topicsQuery.isError ? (
        <LoadError
          title={t("pubsub.topics.loadFailed")}
          error={topicsQuery.error}
          onRetry={() => topicsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={topics}
          getRowId={(row) => row.topicId}
          labels={tableLabels}
          filterText={(row) => row.name}
          query={query}
          onQueryChange={setQuery}
          facets={facets}
          filterValues={facetValues}
          onFilterValuesChange={setFacetValues}
          loading={topicsQuery.isPending}
          emptyState={
            <EmptyState
              title={t("pubsub.topics.empty")}
              description={t("pubsub.topics.emptyDescription")}
              action={<Button onClick={() => handleCreateOpenChange(true)}>{t("pubsub.topics.create")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
