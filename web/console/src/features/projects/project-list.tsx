import { type ApiClients, getErrorMessage, type Project, ProjectState } from "@minerva/api-client";
import { currentLocale, formatDate, useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  DropdownMenuItem,
  EmptyState,
  FormDialog,
  FormField,
  Input,
  PageHeader,
  RowActions,
  StatusBadge,
  TableLink,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link } from "react-router-dom";
import { useCurrentOrganization } from "../../lib/current-organization-context";
import { IdCell } from "../../lib/id-cell";
import { RenameDialog } from "../../lib/rename-dialog";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { nameWithShortId } from "../../lib/short-id";
import { ProjectEnvironmentCount } from "./project-environment-count";

interface ProjectListProps {
  apiClients: ApiClients;
}

// Mirrors services/project.InternalProjectID; the server refuses to delete it
// (FAILED_PRECONDITION), so the UI just does not offer the button.
const INTERNAL_PROJECT_ID = "00000000-0000-0000-0000-000000000000";

const STATE_LABEL_KEYS: Partial<Record<ProjectState, string>> = {
  [ProjectState.DELETE_REQUESTED]: "projectList.state.pendingDeletion",
  [ProjectState.DELETING]: "projectList.state.deleting",
  [ProjectState.DELETED]: "projectList.state.deleted",
};

export function ProjectList({ apiClients }: ProjectListProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { organizationId } = useCurrentOrganization();
  const paths = useScopePaths();
  const [query, setQuery] = useQueryParam("q");
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [createError, setCreateError] = useState("");
  const [projectToRename, setProjectToRename] = useState<Project | null>(null);
  const [renameError, setRenameError] = useState("");
  const [projectToDelete, setProjectToDelete] = useState<Project | null>(null);
  const tableLabels = useTableLabels(t("projectList.filter"));

  const projectsQuery = useQuery({
    queryKey: ["projects", organizationId],
    queryFn: async () => await apiClients.projectAdmin.listProjects({ organizationId }),
    // An empty organization_id makes the server list the Projects of every
    // Organization the caller belongs to, so wait for an explicit selection.
    enabled: organizationId !== "",
  });
  const projects: readonly Project[] = projectsQuery.data?.projects ?? [];

  // UI-side error handling only surfaces the server's decision; CheckPermission
  // on the server is the sole authorization check (web-console-design.md 9章).
  const showFailure = (fallbackKey: string) => (error: unknown) => {
    toast({ title: getErrorMessage(error, t(fallbackKey)), variant: "destructive" });
  };

  const createMutation = useMutation({
    mutationFn: async () => await apiClients.projectAdmin.createProject({ name, organizationId }),
    onSuccess: () => {
      setCreateOpen(false);
      toast({ title: t("projectList.created") });
      queryClient.invalidateQueries({ queryKey: ["projects"] });
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("projectList.createFailed"))),
  });

  const renameMutation = useMutation({
    mutationFn: async ({ projectId, name: newName, etag }: { projectId: string; name: string; etag: string }) =>
      await apiClients.projectAdmin.updateProject({
        projectId,
        resource: { name: newName, etag },
        updateMask: { paths: ["name"] },
      }),
    onSuccess: () => {
      setProjectToRename(null);
      toast({ title: t("projectList.renamed") });
      queryClient.invalidateQueries({ queryKey: ["projects"] });
    },
    onError: (error) => setRenameError(getErrorMessage(error, t("projectList.renameFailed"))),
  });

  const deleteMutation = useMutation({
    mutationFn: async (projectId: string) => await apiClients.projectAdmin.deleteProject({ projectId }),
    onSuccess: () => {
      setProjectToDelete(null);
      toast({ title: t("projectList.deleted") });
      queryClient.invalidateQueries({ queryKey: ["projects"] });
    },
    onError: (error) => {
      setProjectToDelete(null);
      showFailure("projectList.deleteFailed")(error);
    },
  });

  const undeleteMutation = useMutation({
    mutationFn: async (projectId: string) => await apiClients.projectAdmin.undeleteProject({ projectId }),
    onSuccess: () => {
      toast({ title: t("projectList.restored") });
      queryClient.invalidateQueries({ queryKey: ["projects"] });
    },
    onError: showFailure("projectList.restoreFailed"),
  });

  const handleCreateOpenChange = (open: boolean): void => {
    setCreateOpen(open);
    if (open) {
      setName("");
      setCreateError("");
    }
  };

  const handleCreate = (): void => {
    setCreateError("");
    createMutation.mutate();
  };

  const activeCount = projects.filter((project) => project.state === ProjectState.ACTIVE).length;
  const pendingDeletionCount = projects.filter((project) => project.state === ProjectState.DELETE_REQUESTED).length;

  const isBusy = deleteMutation.isPending || undeleteMutation.isPending;

  const renderStatus = (project: Project): React.ReactNode => {
    const labelKey = STATE_LABEL_KEYS[project.state];
    if (!labelKey) return <StatusBadge status="active">{t("projectList.state.active")}</StatusBadge>;
    const label = t(labelKey);
    const expiresAt = project.gracePeriodExpireTime;
    if (project.state !== ProjectState.DELETE_REQUESTED || !expiresAt) {
      return <StatusBadge tone="neutral">{label}</StatusBadge>;
    }
    // Shown in UTC so the date does not silently shift with the viewer's timezone.
    const date = `${formatDate(Number(expiresAt.seconds) * 1000, currentLocale(), "UTC")} UTC`;
    return <StatusBadge tone="warning">{t("projectList.restorableUntil", { state: label, date })}</StatusBadge>;
  };

  const columns: readonly DataTableColumn<Project>[] = [
    {
      id: "name",
      header: t("common.name"),
      cell: (row) =>
        row.state === ProjectState.ACTIVE ? (
          <TableLink asChild>
            <Link to={`${paths.organization()}/p/${formatScopedParam(row.name, row.projectId)}`}>{row.name}</Link>
          </TableLink>
        ) : (
          row.name
        ),
      sortValue: (row) => row.name,
    },
    { id: "id", header: t("common.id"), cell: (row) => <IdCell id={row.projectId} /> },
    { id: "status", header: t("projectList.status"), cell: renderStatus },
    {
      id: "environments",
      header: t("projectList.environments"),
      cell: (row) =>
        row.state === ProjectState.ACTIVE ? (
          <ProjectEnvironmentCount apiClients={apiClients} projectId={row.projectId} />
        ) : null,
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => {
        const canRename = row.state === ProjectState.ACTIVE;
        const canRestore = row.state === ProjectState.DELETE_REQUESTED;
        const canDelete = row.state === ProjectState.ACTIVE && row.projectId !== INTERNAL_PROJECT_ID;
        if (!canRename && !canRestore && !canDelete) return null;
        return (
          <RowActions label={t("common.actionsFor", { name: row.name })}>
            {canRename && (
              <DropdownMenuItem
                disabled={isBusy}
                onSelect={() => {
                  setRenameError("");
                  setProjectToRename(row);
                }}
              >
                {t("projectList.rename")}
              </DropdownMenuItem>
            )}
            {canRestore && (
              <DropdownMenuItem disabled={isBusy} onSelect={() => undeleteMutation.mutate(row.projectId)}>
                {t("projectList.restore")}
              </DropdownMenuItem>
            )}
            {canDelete && (
              <DropdownMenuItem destructive disabled={isBusy} onSelect={() => setProjectToDelete(row)}>
                {t("projectList.delete")}
              </DropdownMenuItem>
            )}
          </RowActions>
        );
      },
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("projectList.title")}
        description={t("projectList.description")}
        actions={<Button onClick={() => handleCreateOpenChange(true)}>{t("projectList.create")}</Button>}
      />

      <FormDialog
        open={createOpen}
        onOpenChange={handleCreateOpenChange}
        title={t("projectList.create")}
        error={createError}
        onSubmit={handleCreate}
        submitLabel={t("common.create")}
        cancelLabel={t("common.cancel")}
        closeLabel={t("common.close")}
        pending={createMutation.isPending}
        submitDisabled={!name}
      >
        <FormField label={t("projectList.nameLabel")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={t("projectList.namePlaceholder")}
              autoComplete="off"
            />
          )}
        </FormField>
      </FormDialog>

      {projectToRename && (
        <RenameDialog
          key={projectToRename.projectId}
          title={t("projectList.renameTitle")}
          nameLabel={t("projectList.nameLabel")}
          submitLabel={t("projectList.renameSubmit")}
          currentName={projectToRename.name}
          pending={renameMutation.isPending}
          error={renameError}
          onSubmit={(newName) => {
            setRenameError("");
            renameMutation.mutate({ projectId: projectToRename.projectId, name: newName, etag: projectToRename.etag });
          }}
          onClose={() => setProjectToRename(null)}
        />
      )}

      <ConfirmDialog
        open={projectToDelete !== null}
        onOpenChange={(open) => {
          if (!open) setProjectToDelete(null);
        }}
        title={t("projectList.deleteTitle")}
        description={t("projectList.deleteDescription", {
          name: nameWithShortId(projectToDelete?.name ?? "", projectToDelete?.projectId ?? ""),
        })}
        details={
          projectToDelete && (
            <p className="text-sm">
              {t("projectList.deleteContents")}{" "}
              <ProjectEnvironmentCount apiClients={apiClients} projectId={projectToDelete.projectId} />
            </p>
          )
        }
        confirmLabel={t("projectList.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={projectToDelete?.name ?? ""}
        typeToConfirmLabel={t("projectList.typeToConfirm", { name: projectToDelete?.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => projectToDelete && deleteMutation.mutate(projectToDelete.projectId)}
      />

      {projectsQuery.isSuccess && projects.length > 0 && (
        <p
          role="status"
          aria-label={t("projectList.summary")}
          className="mb-4 flex gap-4 text-sm text-muted-foreground"
        >
          <span>{t("projectList.activeCount", { count: activeCount })}</span>
          {pendingDeletionCount > 0 && (
            <span>{t("projectList.pendingDeletionCount", { count: pendingDeletionCount })}</span>
          )}
        </p>
      )}

      {projectsQuery.isError ? (
        <LoadError
          title={t("projectList.loadFailed")}
          error={projectsQuery.error}
          onRetry={() => projectsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={projects}
          getRowId={(row) => row.projectId}
          labels={tableLabels}
          filterText={(row) => row.name}
          query={query}
          onQueryChange={setQuery}
          loading={projectsQuery.isPending}
          emptyState={
            <EmptyState
              title={t("projectList.empty")}
              description={t("projectList.emptyDescription")}
              action={<Button onClick={() => handleCreateOpenChange(true)}>{t("projectList.create")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
