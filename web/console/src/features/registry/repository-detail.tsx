import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import { Button, ConfirmDialog, DataTable, type DataTableColumn, EmptyState, PageHeader, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { listAllTags } from "./list-all-pages";

interface RepositoryDetailProps {
  apiClients: ApiClients;
}

/** The tags of the repository named by the rest of the URL below `/registry`. */
export function RepositoryDetail({ apiClients }: RepositoryDetailProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const repository = useParams()["*"] ?? "";
  const [query, setQuery] = useQueryParam("q");
  const [tagToDelete, setTagToDelete] = useState<string | null>(null);
  const [deleteRepositoryOpen, setDeleteRepositoryOpen] = useState(false);
  const tableLabels = useTableLabels(t("registry.detail.tagsFilter"));

  const tagsQuery = useQuery({
    queryKey: ["repository-tags", projectId, repository],
    queryFn: async () => await listAllTags(apiClients.registryAdmin, projectId, repository),
  });
  const tags: readonly string[] = tagsQuery.data?.tags ?? [];

  const deleteTagMutation = useMutation({
    mutationFn: async (tag: string) =>
      await apiClients.registryAdmin.deleteTag({ projectId, repositoryName: repository, tagName: tag }),
    onSuccess: () => {
      setTagToDelete(null);
      toast({ title: t("registry.detail.tagDeleted") });
      void queryClient.invalidateQueries({ queryKey: ["repository-tags", projectId, repository] });
    },
    onError: (error) => {
      setTagToDelete(null);
      toast({ title: getErrorMessage(error, t("registry.detail.deleteTagFailed")), variant: "destructive" });
    },
  });

  const deleteRepositoryMutation = useMutation({
    mutationFn: async () => await apiClients.registryAdmin.deleteRepository({ projectId, repositoryName: repository }),
    onSuccess: () => {
      toast({ title: t("registry.deleted") });
      void queryClient.invalidateQueries({ queryKey: ["repositories", projectId] });
      navigate(paths.project("registry"));
    },
    onError: (error) => {
      setDeleteRepositoryOpen(false);
      toast({ title: getErrorMessage(error, t("registry.deleteFailed")), variant: "destructive" });
    },
  });

  const columns: readonly DataTableColumn<string>[] = [
    {
      id: "tag",
      header: t("registry.detail.tagColumn"),
      sortValue: (row) => row,
      cell: (row) => <span className="font-mono text-xs">{row}</span>,
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <Button
          variant="destructive"
          size="sm"
          disabled={deleteTagMutation.isPending}
          onClick={() => setTagToDelete(row)}
        >
          {t("registry.detail.deleteTag")}
        </Button>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        breadcrumbs={
          <Link to={paths.project("registry")} className="text-sm text-muted-foreground hover:text-foreground">
            ← {t("registry.detail.back")}
          </Link>
        }
        title={repository}
        description={t("registry.detail.tagsDescription")}
        actions={
          <Button variant="destructive" onClick={() => setDeleteRepositoryOpen(true)}>
            {t("registry.deleteConfirm")}
          </Button>
        }
      />

      <ConfirmDialog
        open={tagToDelete !== null}
        onOpenChange={(open) => {
          if (!open) setTagToDelete(null);
        }}
        title={t("registry.detail.deleteTagTitle")}
        description={t("registry.detail.deleteTagDescription", { tag: tagToDelete, repository })}
        confirmLabel={t("registry.detail.deleteTag")}
        cancelLabel={t("common.cancel")}
        pending={deleteTagMutation.isPending}
        onConfirm={() => tagToDelete && deleteTagMutation.mutate(tagToDelete)}
      />

      <ConfirmDialog
        open={deleteRepositoryOpen}
        onOpenChange={setDeleteRepositoryOpen}
        title={t("registry.deleteTitle")}
        description={t("registry.deleteDescription", { name: repository })}
        confirmLabel={t("registry.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={repository}
        typeToConfirmLabel={t("registry.typeToConfirm", { name: repository })}
        pending={deleteRepositoryMutation.isPending}
        onConfirm={() => deleteRepositoryMutation.mutate()}
      />

      {tagsQuery.isError ? (
        <LoadError
          title={t("registry.detail.tagsLoadFailed")}
          error={tagsQuery.error}
          onRetry={() => tagsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={tags}
          getRowId={(row) => row}
          labels={tableLabels}
          filterText={(row) => row}
          query={query}
          onQueryChange={setQuery}
          loading={tagsQuery.isPending}
          emptyState={
            <EmptyState
              title={t("registry.detail.tagsEmpty")}
              description={t("registry.detail.tagsEmptyDescription")}
            />
          }
        />
      )}
    </div>
  );
}
