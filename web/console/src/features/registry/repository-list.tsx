import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  DropdownMenuItem,
  EmptyState,
  PageHeader,
  RowActions,
  tableLinkClassName,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { listAllRepositories } from "./list-all-pages";
import { repositoryPath } from "./repository-path";

interface RepositoryListProps {
  apiClients: ApiClients;
}

export function RepositoryList({ apiClients }: RepositoryListProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const [query, setQuery] = useQueryParam("q");
  const [repositoryToDelete, setRepositoryToDelete] = useState<string | null>(null);
  const tableLabels = useTableLabels(t("registry.filter"));

  const repositoriesQuery = useQuery({
    queryKey: ["repositories", projectId],
    queryFn: async () => await listAllRepositories(apiClients.registryAdmin, projectId),
  });
  const repositories: readonly string[] = repositoriesQuery.data?.repositories ?? [];

  const deleteMutation = useMutation({
    mutationFn: async (repository: string) =>
      await apiClients.registryAdmin.deleteRepository({ projectId, repositoryName: repository }),
    onSuccess: () => {
      setRepositoryToDelete(null);
      toast({ title: t("registry.deleted") });
      void queryClient.invalidateQueries({ queryKey: ["repositories", projectId] });
    },
    onError: (error) => {
      setRepositoryToDelete(null);
      toast({ title: getErrorMessage(error, t("registry.deleteFailed")), variant: "destructive" });
    },
  });

  const columns: readonly DataTableColumn<string>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => row,
      cell: (row) => (
        <Link
          to={paths.project(`registry/${repositoryPath(row)}`)}
          className={`${tableLinkClassName} font-mono text-xs`}
        >
          {row}
        </Link>
      ),
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <RowActions label={t("common.actionsFor", { name: row })}>
          <DropdownMenuItem destructive disabled={deleteMutation.isPending} onSelect={() => setRepositoryToDelete(row)}>
            {t("registry.delete")}
          </DropdownMenuItem>
        </RowActions>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader title={t("registry.title")} description={t("registry.description")} />

      <ConfirmDialog
        open={repositoryToDelete !== null}
        onOpenChange={(open) => {
          if (!open) setRepositoryToDelete(null);
        }}
        title={t("registry.deleteTitle")}
        description={t("registry.deleteDescription", { name: repositoryToDelete })}
        confirmLabel={t("registry.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={repositoryToDelete ?? ""}
        typeToConfirmLabel={t("registry.typeToConfirm", { name: repositoryToDelete })}
        pending={deleteMutation.isPending}
        onConfirm={() => repositoryToDelete && deleteMutation.mutate(repositoryToDelete)}
      />

      {repositoriesQuery.isError ? (
        <LoadError
          title={t("registry.loadFailed")}
          error={repositoriesQuery.error}
          onRetry={() => repositoriesQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={repositories}
          getRowId={(row) => row}
          labels={tableLabels}
          filterText={(row) => row}
          query={query}
          onQueryChange={setQuery}
          loading={repositoriesQuery.isPending}
          emptyState={<EmptyState title={t("registry.empty")} description={t("registry.emptyDescription")} />}
        />
      )}
    </div>
  );
}
