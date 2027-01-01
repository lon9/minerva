import { type ApiClients, type Environment, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DropdownMenuItem,
  EmptyState,
  FormField,
  Input,
  PageHeader,
  RowActions,
  TableLink,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { IdCell } from "../../lib/id-cell";
import { ManagedBy } from "../../lib/managed-by";
import { RenameDialog } from "../../lib/rename-dialog";
import { isAvailable, statusDetail } from "../../lib/resource-status";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { nameWithShortId } from "../../lib/short-id";
import { EnvironmentDeleteImpact } from "./environment-delete-impact";
import { EnvironmentStatusBadge } from "./environment-status-badge";

interface EnvironmentListProps {
  apiClients: ApiClients;
}

export function EnvironmentList({ apiClients }: EnvironmentListProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const [query, setQuery] = useQueryParam("q");
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [createError, setCreateError] = useState("");
  const [environmentToRename, setEnvironmentToRename] = useState<Environment | null>(null);
  const [renameError, setRenameError] = useState("");
  const [environmentToDelete, setEnvironmentToDelete] = useState<Environment | null>(null);
  const tableLabels = useTableLabels(t("environmentList.filter"));

  const environmentsQuery = useQuery({
    queryKey: ["environments", projectId],
    queryFn: async () => await apiClients.projectAdmin.listEnvironments({ projectId }),
  });
  const environments: readonly Environment[] = environmentsQuery.data?.environments ?? [];

  const createMutation = useMutation({
    mutationFn: async () => await apiClients.projectAdmin.createEnvironment({ projectId, name }),
    onSuccess: () => {
      setCreateOpen(false);
      toast({ title: t("environmentList.created") });
      queryClient.invalidateQueries({ queryKey: ["environments"] });
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("environmentList.createFailed"))),
  });

  const renameMutation = useMutation({
    mutationFn: async ({ environment, name: newName }: { environment: Environment; name: string }) =>
      await apiClients.projectAdmin.updateEnvironment({
        projectId,
        environmentId: environment.environmentId,
        resource: { name: newName, etag: environment.etag },
        updateMask: { paths: ["name"] },
      }),
    onSuccess: () => {
      setEnvironmentToRename(null);
      toast({ title: t("environmentList.renamed") });
      queryClient.invalidateQueries({ queryKey: ["environments"] });
    },
    onError: (error) => setRenameError(getErrorMessage(error, t("environmentList.renameFailed"))),
  });

  const deleteMutation = useMutation({
    mutationFn: async (environmentId: string) =>
      await apiClients.projectAdmin.deleteEnvironment({ projectId, environmentId }),
    onSuccess: () => {
      setEnvironmentToDelete(null);
      toast({ title: t("environmentList.deleted") });
      queryClient.invalidateQueries({ queryKey: ["environments"] });
    },
    onError: (error) => {
      setEnvironmentToDelete(null);
      toast({ title: getErrorMessage(error, t("environmentList.deleteFailed")), variant: "destructive" });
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

  const columns: readonly DataTableColumn<Environment>[] = [
    {
      id: "name",
      header: t("common.name"),
      cell: (row) => (
        <span className="inline-flex items-center gap-2">
          <TableLink asChild>
            <Link to={paths.project(`e/${formatScopedParam(row.name, row.environmentId)}/applications`)}>
              {row.name}
            </Link>
          </TableLink>
          {row.taskId && (
            <TableLink asChild>
              <Link to={paths.project("tasks")}>{t("environmentList.ownedByTask")}</Link>
            </TableLink>
          )}
        </span>
      ),
      sortValue: (row) => row.name,
    },
    { id: "id", header: t("common.id"), cell: (row) => <IdCell id={row.environmentId} /> },
    {
      id: "status",
      header: t("environmentList.columns.status"),
      cell: (row) => <EnvironmentStatusBadge status={row.status} />,
    },
    {
      id: "detail",
      header: t("environmentList.columns.detail"),
      cell: (row) => (isAvailable(row.status) ? "" : statusDetail(row.status)),
    },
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
          <DropdownMenuItem
            onSelect={() => {
              setRenameError("");
              setEnvironmentToRename(row);
            }}
          >
            {t("environmentList.rename")}
          </DropdownMenuItem>
          <DropdownMenuItem
            destructive
            disabled={deleteMutation.isPending}
            onSelect={() => setEnvironmentToDelete(row)}
          >
            {t("environmentList.delete")}
          </DropdownMenuItem>
        </RowActions>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("environmentList.title")}
        description={t("environmentList.description")}
        actions={<Button onClick={() => handleCreateOpenChange(true)}>{t("environmentList.create")}</Button>}
      />

      <Dialog open={createOpen} onOpenChange={handleCreateOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <form onSubmit={handleCreate} className="grid gap-4">
            <DialogHeader>
              <DialogTitle>{t("environmentList.create")}</DialogTitle>
            </DialogHeader>
            <FormField label={t("environmentList.nameLabel")} error={createError}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={t("environmentList.namePlaceholder")}
                  autoComplete="off"
                />
              )}
            </FormField>
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => handleCreateOpenChange(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={!name || createMutation.isPending}>
                {t("common.create")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      {environmentToRename && (
        <RenameDialog
          key={environmentToRename.environmentId}
          title={t("environmentList.renameTitle")}
          nameLabel={t("environmentList.nameLabel")}
          submitLabel={t("environmentList.renameSubmit")}
          currentName={environmentToRename.name}
          pending={renameMutation.isPending}
          error={renameError}
          onSubmit={(newName) => {
            setRenameError("");
            renameMutation.mutate({ environment: environmentToRename, name: newName });
          }}
          onClose={() => setEnvironmentToRename(null)}
        />
      )}

      <ConfirmDialog
        open={environmentToDelete !== null}
        onOpenChange={(open) => {
          if (!open) setEnvironmentToDelete(null);
        }}
        title={t("environmentList.deleteTitle")}
        description={t("environmentList.deleteDescription", {
          name: nameWithShortId(environmentToDelete?.name ?? "", environmentToDelete?.environmentId ?? ""),
        })}
        details={
          environmentToDelete && (
            <EnvironmentDeleteImpact
              apiClients={apiClients}
              projectId={projectId}
              environmentId={environmentToDelete.environmentId}
            />
          )
        }
        confirmLabel={t("environmentList.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={environmentToDelete?.name ?? ""}
        typeToConfirmLabel={t("environmentList.typeToConfirm", { name: environmentToDelete?.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => environmentToDelete && deleteMutation.mutate(environmentToDelete.environmentId)}
      />

      {environmentsQuery.isError ? (
        <LoadError
          title={t("environmentList.loadFailed")}
          error={environmentsQuery.error}
          onRetry={() => environmentsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={environments}
          getRowId={(row) => row.environmentId}
          labels={tableLabels}
          filterText={(row) => row.name}
          query={query}
          onQueryChange={setQuery}
          loading={environmentsQuery.isPending}
          emptyState={
            <EmptyState
              title={t("environmentList.empty")}
              description={t("environmentList.emptyDescription")}
              action={<Button onClick={() => handleCreateOpenChange(true)}>{t("environmentList.create")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
