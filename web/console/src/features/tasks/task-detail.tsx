import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, getErrorMessage, ResourcePhase, type Task } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  EmptyState,
  PageHeader,
  StatusBadge,
  TableLink,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { phaseTone } from "../../lib/resource-status";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { taskStatusKey } from "./task-status";
import { useCloseDescription } from "./use-close-description";
import { type OwnedResource, useTaskResources } from "./use-task-resources";

const EXTEND_SECONDS = 24 * 60 * 60;
const OPEN_POLL_MS = 10_000;
const CLOSING_POLL_MS = 3_000;

function pollInterval(task: Task | undefined): number | false {
  switch (task?.status?.phase) {
    case ResourcePhase.DELETED:
      return false;
    case ResourcePhase.DELETING:
      return CLOSING_POLL_MS;
    default:
      return OPEN_POLL_MS;
  }
}

interface TaskDetailProps {
  apiClients: ApiClients;
  taskId: string;
}

export function TaskDetail({ apiClients, taskId }: TaskDetailProps): React.ReactElement {
  const { t } = useTranslation();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();

  const taskQuery = useQuery({
    queryKey: ["tasks", projectId, taskId],
    queryFn: async () => await apiClients.projectAdmin.getTask({ projectId, taskId }),
    refetchInterval: (query) => pollInterval(query.state.data),
  });

  const back = (
    <TableLink asChild>
      <Link to={paths.project("tasks")}>{t("taskDetail.back")}</Link>
    </TableLink>
  );

  // Closed Tasks are deleted after 90 days (ADR-0157).
  if (taskQuery.error instanceof ConnectError && taskQuery.error.code === Code.NotFound) {
    return (
      <div className="p-8">
        <EmptyState title={t("taskDetail.notFound")} description={t("taskDetail.notFoundBody")} action={back} />
      </div>
    );
  }
  if (!taskQuery.data) {
    return (
      <div className="p-8">
        {taskQuery.isError ? (
          <LoadError title={t("taskList.loadFailed")} error={taskQuery.error} onRetry={() => taskQuery.refetch()} />
        ) : (
          <div>{t("common.loading")}</div>
        )}
      </div>
    );
  }
  return <TaskView apiClients={apiClients} task={taskQuery.data} back={back} />;
}

interface TaskViewProps {
  apiClients: ApiClients;
  task: Task;
  back: React.ReactNode;
}

function TaskView({ apiClients, task, back }: TaskViewProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const paths = useScopePaths();
  const { projectId } = useCurrentProject();
  const { currentUser } = useAuth();
  const [confirming, setConfirming] = useState<"close" | "stop" | null>(null);
  const tableLabels = useTableLabels(t("taskDetail.filter"));
  const projectTasksQuery = useQuery({
    queryKey: ["tasks", projectId],
    queryFn: async () => await apiClients.projectAdmin.listTasks({ projectId }),
  });
  const closeDescription = useCloseDescription(projectTasksQuery.data?.tasks ?? []);
  const { resources, failedKinds, isLoading } = useTaskResources(
    apiClients,
    projectId,
    task.taskId,
    pollInterval(task),
  );

  // Removing an MCP client stops the agent (ADR-0169), and a user can only
  // remove their own: offer it for the viewer's own Tasks only.
  const isMine =
    task.clientId !== "" && currentUser?.id === task.createdBy && task.status?.phase !== ResourcePhase.DELETED;
  const clientsQuery = useQuery({
    queryKey: ["mcp-clients"],
    queryFn: async () => await apiClients.iamAdmin.listMcpClients({}),
    enabled: isMine,
  });
  const agent = isMine ? clientsQuery.data?.mcpClients.find((client) => client.clientId === task.clientId) : undefined;

  const refresh = (): void => {
    void queryClient.invalidateQueries({ queryKey: ["tasks"] });
    void queryClient.invalidateQueries({ queryKey: ["environments"] });
  };
  const fail = (fallback: string) => (error: unknown) =>
    toast({ title: getErrorMessage(error, fallback), variant: "destructive" });

  const extendMutation = useMutation({
    mutationFn: async () =>
      await apiClients.projectAdmin.extendTask({ projectId, taskId: task.taskId, ttlSeconds: EXTEND_SECONDS }),
    onSuccess: () => {
      toast({ title: t("taskList.extended") });
      refresh();
    },
    onError: fail(t("taskList.extendFailed")),
  });
  const closeMutation = useMutation({
    mutationFn: async () => await apiClients.projectAdmin.closeTask({ taskId: task.taskId }),
    onSuccess: () => {
      toast({ title: t("taskList.closing") });
      refresh();
    },
    onError: fail(t("taskList.closeFailed")),
    onSettled: () => setConfirming(null),
  });
  const stopMutation = useMutation({
    mutationFn: async (clientId: string) => await apiClients.iamAdmin.deleteMcpClient({ clientId }),
    onSuccess: () => {
      toast({ title: t("taskDetail.stopped") });
      void queryClient.invalidateQueries({ queryKey: ["mcp-clients"] });
      refresh();
    },
    onError: fail(t("taskDetail.stopFailed")),
    onSettled: () => setConfirming(null),
  });

  const phase = task.status?.phase;
  const isOpen = phase === ResourcePhase.AVAILABLE;
  const isBlocked = phase === ResourcePhase.DELETING && task.status?.reason === "DeletionBlocked";

  const columns: readonly DataTableColumn<OwnedResource>[] = [
    {
      id: "kind",
      header: t("taskDetail.columns.kind"),
      sortValue: (row) => t(`taskDetail.kinds.${row.kind}`),
      cell: (row) => t(`taskDetail.kinds.${row.kind}`),
    },
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => row.name,
      cell: (row) =>
        row.taskId ? (
          <TableLink asChild>
            <Link to={paths.project(`tasks/${row.taskId}`)}>{row.name}</Link>
          </TableLink>
        ) : (
          row.name
        ),
    },
    { id: "environment", header: t("taskDetail.columns.environment"), cell: (row) => row.environment },
    {
      id: "status",
      header: t("taskList.columns.status"),
      cell: (row) =>
        row.status?.reason ? <StatusBadge tone={phaseTone(row.status)}>{row.status.reason}</StatusBadge> : null,
    },
  ];

  const facts: readonly (readonly [string, React.ReactNode])[] = [
    [
      t("taskList.columns.status"),
      <StatusBadge key="status" tone={phaseTone(task.status)}>
        {t(`taskList.status.${taskStatusKey(task)}`)}
      </StatusBadge>,
    ],
    ...(phase === ResourcePhase.DELETED
      ? []
      : [[t("taskList.columns.expires"), <TimestampCell key="expires" timestamp={task.expireTime} />] as const]),
    [t("taskDetail.agent"), agent?.name ?? (task.clientId || t("taskDetail.noAgent"))],
    [t("taskDetail.createdBy"), task.createdBy],
    ...(task.parentTaskId
      ? [
          [
            t("taskDetail.parent"),
            <TableLink key="parent" asChild>
              <Link to={paths.project(`tasks/${task.parentTaskId}`)}>{task.parentTaskId}</Link>
            </TableLink>,
          ] as const,
        ]
      : []),
  ];

  return (
    <div className="p-8">
      <div className="mb-4">{back}</div>
      <PageHeader title={task.description || t("taskDetail.untitled")} description={task.taskId} />

      <ConfirmDialog
        open={confirming === "close"}
        onOpenChange={(open) => {
          if (!open) setConfirming(null);
        }}
        title={t("taskList.closeTitle")}
        description={closeDescription(task)}
        confirmLabel={t("taskList.closeConfirm")}
        cancelLabel={t("common.cancel")}
        pending={closeMutation.isPending}
        onConfirm={() => closeMutation.mutate()}
      />
      <ConfirmDialog
        open={confirming === "stop" && agent !== undefined}
        onOpenChange={(open) => {
          if (!open) setConfirming(null);
        }}
        title={t("taskDetail.stopTitle", { name: agent?.name })}
        description={t("taskDetail.stopDescription")}
        confirmLabel={t("taskDetail.stop")}
        cancelLabel={t("common.cancel")}
        pending={stopMutation.isPending}
        onConfirm={() => agent && stopMutation.mutate(agent.clientId)}
      />

      <dl className="mb-4 grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2 text-sm">
        {facts.map(([label, value]) => (
          <React.Fragment key={label}>
            <dt className="text-muted-foreground">{label}</dt>
            <dd>{value}</dd>
          </React.Fragment>
        ))}
      </dl>
      {task.status?.message ? (
        <p className="mb-4 rounded border border-warning/40 bg-warning-muted p-4 text-warning" role="status">
          {task.status.message}
        </p>
      ) : null}

      <div className="mb-8 flex flex-wrap gap-2">
        {isOpen && (
          <Button variant="outline" disabled={extendMutation.isPending} onClick={() => extendMutation.mutate()}>
            {t("taskList.extend")}
          </Button>
        )}
        {(isOpen || isBlocked) && (
          <Button variant="outline" onClick={() => setConfirming("close")}>
            {isBlocked ? t("taskDetail.retryCleanup") : t("taskList.close")}
          </Button>
        )}
        {agent && (
          <Button variant="destructive" onClick={() => setConfirming("stop")}>
            {t("taskDetail.stop")}
          </Button>
        )}
      </div>

      <h2 className="mb-2 text-lg font-semibold">{t("taskDetail.resources")}</h2>
      {failedKinds.length > 0 && (
        <p className="mb-2 text-destructive" role="alert">
          {t("taskDetail.listFailed", { kinds: failedKinds.map((kind) => t(`taskDetail.kinds.${kind}`)).join(", ") })}
        </p>
      )}
      <DataTable
        columns={columns}
        data={resources}
        getRowId={(row) => row.key}
        labels={tableLabels}
        filterText={(row) => row.name}
        loading={isLoading && resources.length === 0}
        emptyState={<EmptyState title={t("taskDetail.empty")} description={t("taskDetail.emptyDescription")} />}
      />
    </div>
  );
}
