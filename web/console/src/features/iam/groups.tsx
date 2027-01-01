import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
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
import { Link } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { IdCell } from "../../lib/id-cell";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { groupsQueryKey } from "./group-model";

type GroupRow = { groupId: string; name: string };

export function GroupList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const [query, setQuery] = useQueryParam("q");
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [createError, setCreateError] = useState("");
  const [toDelete, setToDelete] = useState<GroupRow | null>(null);
  const tableLabels = useTableLabels(t("groups.filter"));

  const groupsQuery = useQuery({
    queryKey: groupsQueryKey(projectId),
    queryFn: async () => await apiClients.iamAdmin.listGroups({ projectId }),
    enabled: projectId !== "",
  });
  const groups: readonly GroupRow[] = groupsQuery.data?.groups ?? [];

  const refresh = (): void => {
    void queryClient.invalidateQueries({ queryKey: groupsQueryKey(projectId) });
  };

  // UI-side error handling only surfaces the server's decision; CheckPermission
  // on the server is the sole authorization check (web-console-design.md 9章).
  const createMutation = useMutation({
    mutationFn: async () => await apiClients.iamAdmin.createGroup({ projectId, name: name.trim() }),
    onSuccess: () => {
      setCreateOpen(false);
      refresh();
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("groups.createFailed"))),
  });

  const deleteMutation = useMutation({
    mutationFn: async (groupId: string) => await apiClients.iamAdmin.deleteGroup({ groupId }),
    onSuccess: () => {
      toast({ title: t("groups.deleted") });
      refresh();
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("groups.deleteFailed")), variant: "destructive" }),
    onSettled: () => setToDelete(null),
  });

  const handleCreateOpenChange = (open: boolean): void => {
    setCreateOpen(open);
    if (open) {
      setName("");
      setCreateError("");
    }
  };

  const columns: readonly DataTableColumn<GroupRow>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => row.name,
      cell: (row) => (
        <Link to={formatScopedParam(row.name, row.groupId)} className={tableLinkClassName}>
          {row.name}
        </Link>
      ),
    },
    { id: "id", header: t("common.id"), cell: (row) => <IdCell id={row.groupId} /> },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <Button
          variant="destructive"
          size="sm"
          aria-label={t("groups.deleteGroup", { name: row.name })}
          disabled={deleteMutation.isPending}
          onClick={() => setToDelete(row)}
        >
          {t("common.delete")}
        </Button>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("groups.title")}
        description={t("groups.description")}
        actions={<Button onClick={() => handleCreateOpenChange(true)}>{t("groups.create")}</Button>}
      />

      <Dialog open={createOpen} onOpenChange={handleCreateOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setCreateError("");
              createMutation.mutate();
            }}
            className="grid gap-4"
          >
            <DialogHeader>
              <DialogTitle>{t("groups.create")}</DialogTitle>
            </DialogHeader>
            <FormField label={t("common.name")} error={createError}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={t("groups.namePlaceholder")}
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

      <ConfirmDialog
        open={toDelete !== null}
        onOpenChange={(open) => {
          if (!open) setToDelete(null);
        }}
        title={t("groups.deleteTitle")}
        description={t("groups.deleteDescription", { name: toDelete?.name })}
        confirmLabel={t("groups.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={toDelete?.name ?? ""}
        typeToConfirmLabel={t("groups.typeToConfirm", { name: toDelete?.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => toDelete && deleteMutation.mutate(toDelete.groupId)}
      />

      {groupsQuery.isError ? (
        <LoadError title={t("groups.loadFailed")} error={groupsQuery.error} onRetry={() => groupsQuery.refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={groups}
          getRowId={(row) => row.groupId}
          labels={tableLabels}
          filterText={(row) => row.name}
          query={query}
          onQueryChange={setQuery}
          loading={groupsQuery.isPending}
          emptyState={<EmptyState title={t("groups.empty")} description={t("groups.emptyDescription")} />}
        />
      )}
    </div>
  );
}
