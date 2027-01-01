import { timestampDate } from "@bufbuild/protobuf/wkt";
import { getErrorMessage, ProjectDeletionTaskState, ProjectState } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import { LoadError } from "@minerva/shell";
import {
  Button,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  FormField,
  PageHeader,
  StatusBadge,
  Textarea,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useMemo, useState } from "react";
import { Link, useLocation, useParams } from "react-router-dom";
import { DagCanvas } from "../../components/dag/dag-canvas";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import {
  formatGraceRemaining,
  isAwaitingOperator,
  pollIntervalFor,
  projectStateLabelKey,
  taskStateStyle,
  toDeletionDag,
} from "./model";
import { PROJECT_DELETIONS_QUERY_KEY, projectDeletionQueryKey } from "./query-keys";

interface ProjectDeletionDetailFeatureProps {
  /** Injected so the grace-period countdown is deterministic in tests. */
  now?: () => Date;
}

/**
 * One Project's deletion cascade (ADR-0074/0077): the per-service tasks as a
 * read-only DAG (edges dependent -> dependency, deleted in that order), the
 * selected task's details, and - for a FAILED task - the Operator's Retry and
 * Skip. Refreshes every 5 seconds only while the cascade runs (DELETING).
 */
export default function ProjectDeletionDetailFeature(props: ProjectDeletionDetailFeatureProps): React.ReactElement {
  const { projectId = "" } = useParams();
  // The list link carries the Project's name; a direct visit has only the id.
  const projectName = (useLocation().state as { projectName?: string } | null)?.projectName;
  // Keyed so selection, dialog and error state never leak between Projects
  // when the route is reused for another :projectId.
  return <ProjectDeletionDetail key={projectId} projectId={projectId} projectName={projectName} {...props} />;
}

function formatTimestamp(value: Parameters<typeof timestampDate>[0]): string {
  return formatDateTime(timestampDate(value), currentLocale());
}

function ProjectDeletionDetail({
  projectId,
  projectName,
  now = () => new Date(),
}: ProjectDeletionDetailFeatureProps & { projectId: string; projectName?: string }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const auth = useAuth();
  const apiClients = buildOperatorApiClients(auth);
  const queryClient = useQueryClient();
  const [selectedService, setSelectedService] = useState<string | null>(null);
  // The service whose Skip dialog is open, fixed when it opens: the dialog is
  // about that task even if the selection moves on.
  const [skipTarget, setSkipTarget] = useState<string | null>(null);
  const [skipReason, setSkipReason] = useState("");
  const [skipError, setSkipError] = useState("");

  const deletionQuery = useQuery({
    queryKey: projectDeletionQueryKey(projectId),
    queryFn: () => apiClients.projectPlatformAdmin.getProjectDeletion({ projectId }),
    refetchInterval: (query) => pollIntervalFor(query.state.data?.state),
  });
  const data = deletionQuery.data;

  const refresh = (): void => {
    void queryClient.invalidateQueries({ queryKey: projectDeletionQueryKey(projectId) });
    void queryClient.invalidateQueries({ queryKey: PROJECT_DELETIONS_QUERY_KEY });
  };

  const retryMutation = useMutation({
    mutationFn: async (serviceName: string) => {
      await apiClients.projectPlatformAdmin.retryProjectDeletionTask({ projectId, serviceName });
      return serviceName;
    },
    onSuccess: (serviceName) => {
      toast({ title: t("projectDeletions.retryRequested", { service: serviceName }) });
      refresh();
    },
    onError: (err) => toast({ title: getErrorMessage(err, t("projectDeletions.retryFailed")), variant: "destructive" }),
  });

  const skipMutation = useMutation({
    mutationFn: async ({ serviceName, reason }: { serviceName: string; reason: string }) => {
      await apiClients.projectPlatformAdmin.skipProjectDeletionTask({ projectId, serviceName, reason });
      return serviceName;
    },
    onSuccess: (serviceName) => {
      setSkipTarget(null);
      setSkipReason("");
      toast({ title: t("projectDeletions.skipped", { service: serviceName }) });
      refresh();
    },
    onError: (err) => setSkipError(getErrorMessage(err, t("projectDeletions.skipFailed"))),
  });

  const dag = useMemo(() => toDeletionDag(data?.tasks ?? [], data?.edges ?? []), [data]);
  const canvasNodes = useMemo(
    () =>
      dag.nodes.map((node) => {
        const style = taskStateStyle(node.state);
        return {
          id: node.id,
          title: node.id,
          subtitle: t("projectDeletions.nodeSubtitle", { stage: node.stage + 1, state: t(style.labelKey) }),
          className: style.className,
        };
      }),
    [dag, t],
  );
  const selected = dag.nodes.find((node) => node.id === selectedService) ?? null;
  // The dialog is open only while its task is still FAILED: if another
  // operator retried it meanwhile, confirming would skip an unreviewed task.
  const skipTask =
    dag.nodes.find((node) => node.id === skipTarget && node.state === ProjectDeletionTaskState.FAILED) ?? null;
  const trimmedReason = skipReason.trim();

  return (
    <div className="p-8 space-y-6">
      <PageHeader
        breadcrumbs={
          <Link to="/project-deletions" className="text-sm text-primary hover:underline">
            {t("projectDeletions.back")}
          </Link>
        }
        title={t("projectDeletions.detailTitle", { id: projectName ?? projectId })}
        description={
          projectName
            ? `${t("projectDeletions.detailProjectId", { id: projectId })} ${t("projectDeletions.detailDescription")}`
            : t("projectDeletions.detailDescription")
        }
        className="pb-0"
      />

      {deletionQuery.isError ? (
        <LoadError
          title={t("projectDeletions.loadDetailFailed")}
          error={deletionQuery.error}
          onRetry={() => deletionQuery.refetch()}
        />
      ) : null}

      {data && (
        <>
          <div className="flex flex-wrap items-center gap-6 text-sm">
            <StatusBadge tone={data.state === ProjectState.DELETED ? "neutral" : "warning"}>
              {t(projectStateLabelKey(data.state))}
            </StatusBadge>
            {isAwaitingOperator(data.status) ? (
              <StatusBadge tone="destructive" title={data.status?.message}>
                {t("projectDeletions.awaitingOperator")}
              </StatusBadge>
            ) : null}
            {data.deleteRequestTime && (
              <span>{t("projectDeletions.requestedAt", { date: formatTimestamp(data.deleteRequestTime) })}</span>
            )}
            {data.state === ProjectState.DELETE_REQUESTED && (
              <span>
                {t("projectDeletions.graceLeft", {
                  value: formatGraceRemaining(data.gracePeriodExpireTime, now(), t("projectDeletions.expired")),
                })}
              </span>
            )}
          </div>

          <DagCanvas
            nodes={canvasNodes}
            edges={dag.edges}
            selectedId={selectedService}
            onSelect={setSelectedService}
            emptyMessage={t("projectDeletions.noTasks")}
          />

          {selected && (
            <section
              aria-label={t("projectDeletions.taskDetails")}
              className="border border-input rounded-md p-4 space-y-2"
            >
              <h2 className="text-lg font-semibold">{selected.id}</h2>
              <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-sm">
                <dt className="font-medium">{t("projectDeletions.state")}</dt>
                <dd>{t(taskStateStyle(selected.state).labelKey)}</dd>
                <dt className="font-medium">{t("projectDeletions.attempts")}</dt>
                <dd>{selected.attempts}</dd>
                <dt className="font-medium">{t("projectDeletions.lastError")}</dt>
                <dd>{selected.lastError || "—"}</dd>
                {selected.state === ProjectDeletionTaskState.SKIPPED && (
                  <>
                    <dt className="font-medium">{t("projectDeletions.skippedBy")}</dt>
                    <dd>{selected.skippedBy || "—"}</dd>
                    <dt className="font-medium">{t("projectDeletions.skipReason")}</dt>
                    <dd>{selected.skipReason || "—"}</dd>
                  </>
                )}
                <dt className="font-medium">{t("projectDeletions.updated")}</dt>
                <dd>{selected.updatedAt ? formatTimestamp(selected.updatedAt) : "—"}</dd>
              </dl>
              {selected.state === ProjectDeletionTaskState.FAILED && (
                <div className="flex gap-2 pt-2">
                  <Button
                    size="sm"
                    onClick={() => retryMutation.mutate(selected.id)}
                    disabled={retryMutation.isPending}
                  >
                    {t("projectDeletions.retry")}
                  </Button>
                  <Button
                    size="sm"
                    variant="destructive"
                    onClick={() => {
                      setSkipReason("");
                      setSkipError("");
                      setSkipTarget(selected.id);
                    }}
                  >
                    {t("projectDeletions.skip")}
                  </Button>
                </div>
              )}
            </section>
          )}
        </>
      )}

      <Dialog
        open={skipTask !== null}
        onOpenChange={(open) => {
          if (!open) setSkipTarget(null);
        }}
      >
        <DialogContent aria-describedby="skip-description">
          <div className="grid gap-4">
            <DialogHeader>
              <DialogTitle>{t("projectDeletions.skipTitle", { service: skipTask?.id ?? "" })}</DialogTitle>
            </DialogHeader>
            <p id="skip-description" className="text-sm text-muted-foreground">
              {t("projectDeletions.skipDescription")}
            </p>
            <FormField label={t("projectDeletions.reason")}>
              {(controlProps) => (
                <Textarea {...controlProps} value={skipReason} onChange={(e) => setSkipReason(e.target.value)} />
              )}
            </FormField>
            {skipError ? (
              <p role="alert" className="text-sm text-destructive">
                {skipError}
              </p>
            ) : null}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => setSkipTarget(null)}>
                {t("common.cancel")}
              </Button>
              <Button
                variant="destructive"
                disabled={trimmedReason === "" || skipMutation.isPending}
                onClick={() => skipTask && skipMutation.mutate({ serviceName: skipTask.id, reason: trimmedReason })}
              >
                {t("projectDeletions.confirmSkip")}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
