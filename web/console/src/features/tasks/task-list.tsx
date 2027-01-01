import { type ApiClients, getErrorMessage, ResourcePhase, type Task } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useTableLabels } from "@minerva/shell";
import {
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  DropdownMenuItem,
  EmptyState,
  PageHeader,
  RowActions,
  StatusBadge,
  TableLink,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { IdCell } from "../../lib/id-cell";
import { phaseTone } from "../../lib/resource-status";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { taskStatusKey } from "./task-status";
import { flattenTaskTree, type TaskTreeRow } from "./task-tree";
import { useCloseDescription } from "./use-close-description";

interface TaskListProps {
  apiClients: ApiClients;
}

const INDENT_REM = 1.5;
const EXTEND_SECONDS = 24 * 60 * 60;

export function TaskList({ apiClients }: TaskListProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const [taskToClose, setTaskToClose] = useState<Task | null>(null);
  const tableLabels = useTableLabels(t("taskList.filter"));

  const tasksQuery = useQuery({
    queryKey: ["tasks", projectId],
    queryFn: async () => await apiClients.projectAdmin.listTasks({ projectId }),
  });
  const tasks: readonly Task[] = tasksQuery.data?.tasks ?? [];
  const closeDescription = useCloseDescription(tasks);
  const rows = useMemo(() => flattenTaskTree(tasks), [tasks]);

  const extendMutation = useMutation({
    mutationFn: async (taskId: string) =>
      await apiClients.projectAdmin.extendTask({ projectId, taskId, ttlSeconds: EXTEND_SECONDS }),
    onSuccess: () => {
      toast({ title: t("taskList.extended") });
      queryClient.invalidateQueries({ queryKey: ["tasks"] });
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("taskList.extendFailed")), variant: "destructive" }),
  });

  const closeMutation = useMutation({
    mutationFn: async (taskId: string) => await apiClients.projectAdmin.closeTask({ taskId }),
    onSuccess: () => {
      setTaskToClose(null);
      toast({ title: t("taskList.closing") });
      queryClient.invalidateQueries({ queryKey: ["tasks"] });
      queryClient.invalidateQueries({ queryKey: ["environments"] });
    },
    onError: (error) => {
      setTaskToClose(null);
      toast({ title: getErrorMessage(error, t("taskList.closeFailed")), variant: "destructive" });
    },
  });

  const columns: readonly DataTableColumn<TaskTreeRow>[] = [
    {
      id: "description",
      header: t("taskList.columns.description"),
      cell: ({ task, depth }) => (
        <span data-depth={depth} style={{ paddingLeft: `${depth * INDENT_REM}rem` }} className="inline-block">
          <TableLink asChild>
            <Link data-testid="task-name" to={paths.project(`tasks/${task.taskId}`)}>
              {task.description || task.taskId}
            </Link>
          </TableLink>
        </span>
      ),
    },
    { id: "id", header: t("common.id"), cell: ({ task: row }) => <IdCell id={row.taskId} /> },
    {
      id: "status",
      header: t("taskList.columns.status"),
      cell: ({ task: row }) => (
        <StatusBadge tone={phaseTone(row.status)}>{t(`taskList.status.${taskStatusKey(row)}`)}</StatusBadge>
      ),
    },
    { id: "detail", header: t("taskList.columns.detail"), cell: ({ task: row }) => row.status?.message ?? "" },
    {
      id: "expires",
      header: t("taskList.columns.expires"),
      cell: ({ task: row }) => <TimestampCell timestamp={row.expireTime} />,
    },
    {
      id: "actions",
      header: "",
      cell: ({ task: row }) =>
        row.status?.phase === ResourcePhase.DELETED ? null : (
          <RowActions label={t("common.actionsFor", { name: row.description })}>
            {row.status?.phase === ResourcePhase.AVAILABLE && (
              <DropdownMenuItem onSelect={() => extendMutation.mutate(row.taskId)}>
                {t("taskList.extend")}
              </DropdownMenuItem>
            )}
            <DropdownMenuItem onSelect={() => setTaskToClose(row)}>{t("taskList.close")}</DropdownMenuItem>
          </RowActions>
        ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader title={t("taskList.title")} description={t("taskList.description")} />

      <ConfirmDialog
        open={taskToClose !== null}
        onOpenChange={(open) => {
          if (!open) setTaskToClose(null);
        }}
        title={t("taskList.closeTitle")}
        description={taskToClose ? closeDescription(taskToClose) : ""}
        confirmLabel={t("taskList.closeConfirm")}
        cancelLabel={t("common.cancel")}
        pending={closeMutation.isPending}
        onConfirm={() => taskToClose && closeMutation.mutate(taskToClose.taskId)}
      />

      {tasksQuery.isError ? (
        <LoadError title={t("taskList.loadFailed")} error={tasksQuery.error} onRetry={() => tasksQuery.refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={rows}
          getRowId={(row) => row.task.taskId}
          labels={tableLabels}
          filterText={(row) => row.task.description}
          loading={tasksQuery.isPending}
          emptyState={<EmptyState title={t("taskList.empty")} description={t("taskList.emptyDescription")} />}
        />
      )}
    </div>
  );
}
