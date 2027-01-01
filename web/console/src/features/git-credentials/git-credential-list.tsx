import { type ApiClients, type GitCredential, getErrorMessage } from "@minerva/api-client";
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
  PageHeader,
  RowActions,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { nameWithShortId } from "../../lib/short-id";
import { useCredentialTypeLabel } from "./credential-type";
import { GitCredentialForm } from "./git-credential-form";
import { GitHubAppPanel } from "./github-app-panel";

interface GitCredentialListProps {
  apiClients: ApiClients;
}

export function GitCredentialList({ apiClients }: GitCredentialListProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId, environmentId } = useCurrentProject();
  const typeLabel = useCredentialTypeLabel();
  const [query, setQuery] = useQueryParam("q");
  const [registerOpen, setRegisterOpen] = useState(false);
  const [credentialToDelete, setCredentialToDelete] = useState<GitCredential | null>(null);
  const tableLabels = useTableLabels(t("gitCredentials.filter"));

  const listQuery = useQuery({
    queryKey: ["git-credentials", projectId, environmentId],
    queryFn: async () => await apiClients.gitCredentialAdmin.listGitCredentials({ projectId, environmentId }),
  });
  const credentials: readonly GitCredential[] = listQuery.data?.gitCredentials ?? [];

  const deleteMutation = useMutation({
    mutationFn: async (gitCredentialId: string) =>
      await apiClients.gitCredentialAdmin.deleteGitCredential({ projectId, environmentId, gitCredentialId }),
    onSuccess: () => {
      setCredentialToDelete(null);
      toast({ title: t("gitCredentials.deleted") });
      void queryClient.invalidateQueries({ queryKey: ["git-credentials"] });
    },
    // A credential still used by an Application or a Build is refused by the
    // server; its message says so, so it is shown as is.
    onError: (error) => {
      setCredentialToDelete(null);
      toast({ title: getErrorMessage(error, t("gitCredentials.deleteFailed")), variant: "destructive" });
    },
  });

  const columns: readonly DataTableColumn<GitCredential>[] = [
    {
      id: "id",
      header: t("gitCredentials.columns.id"),
      cell: (row) => <span className="font-mono text-xs">{row.gitCredentialId}</span>,
    },
    {
      id: "name",
      header: t("gitCredentials.columns.name"),
      sortValue: (row) => row.displayName,
      cell: (row) => row.displayName,
    },
    { id: "type", header: t("gitCredentials.columns.type"), cell: (row) => typeLabel(row.type) },
    {
      id: "target",
      header: t("gitCredentials.columns.target"),
      cell: (row) => row.githubRepository?.repositoryFullName || row.host,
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
        <RowActions label={t("common.actionsFor", { name: row.displayName })}>
          <DropdownMenuItem destructive disabled={deleteMutation.isPending} onSelect={() => setCredentialToDelete(row)}>
            {t("gitCredentials.delete")}
          </DropdownMenuItem>
        </RowActions>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("gitCredentials.title")}
        description={t("gitCredentials.description")}
        actions={<Button onClick={() => setRegisterOpen(true)}>{t("gitCredentials.register")}</Button>}
      />

      <GitHubAppPanel apiClients={apiClients} projectId={projectId} />

      <Dialog open={registerOpen} onOpenChange={setRegisterOpen}>
        <DialogContent aria-describedby={undefined} className="max-h-[90vh] max-w-xl overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{t("gitCredentials.register")}</DialogTitle>
          </DialogHeader>
          <div className="mt-4">
            <GitCredentialForm
              apiClients={apiClients}
              projectId={projectId}
              environmentId={environmentId}
              onRegistered={() => {
                setRegisterOpen(false);
                toast({ title: t("gitCredentials.registered") });
              }}
            />
          </div>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={credentialToDelete !== null}
        onOpenChange={(open) => {
          if (!open) setCredentialToDelete(null);
        }}
        title={t("gitCredentials.deleteTitle")}
        description={t("gitCredentials.deleteDescription", {
          name: nameWithShortId(credentialToDelete?.displayName ?? "", credentialToDelete?.gitCredentialId ?? ""),
        })}
        confirmLabel={t("gitCredentials.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={credentialToDelete?.displayName ?? ""}
        typeToConfirmLabel={t("gitCredentials.typeToConfirm", { name: credentialToDelete?.displayName })}
        pending={deleteMutation.isPending}
        onConfirm={() => credentialToDelete && deleteMutation.mutate(credentialToDelete.gitCredentialId)}
      />

      {listQuery.isError ? (
        <LoadError title={t("gitCredentials.loadFailed")} error={listQuery.error} onRetry={() => listQuery.refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={credentials}
          getRowId={(row) => row.gitCredentialId}
          labels={tableLabels}
          filterText={(row) => `${row.gitCredentialId} ${row.displayName} ${row.host}`}
          query={query}
          onQueryChange={setQuery}
          loading={listQuery.isPending}
          emptyState={
            <EmptyState
              title={t("gitCredentials.empty")}
              description={t("gitCredentials.emptyDescription")}
              action={<Button onClick={() => setRegisterOpen(true)}>{t("gitCredentials.register")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
