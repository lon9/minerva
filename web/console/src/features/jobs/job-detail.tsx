import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { NotFoundPage } from "@minerva/shell";
import { Button, PageHeader, Skeleton, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React from "react";
import { Link, Navigate, Outlet, useLocation, useParams } from "react-router-dom";
import { ForbiddenPage, LoadFailedPage } from "../../app/scope/error-pages";
import { useCurrentProject } from "../../lib/current-project-context";
import { useLiveRefetch } from "../../lib/live-refetch";
import { RouteTabs } from "../../lib/route-tabs";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam, parseScopedParam } from "../../lib/routing/scoped-id";
import { invalidateJobs, type JobDetailContext } from "./job-context";
import { isJobPending, JobStatusBadge, jobTitle } from "./job-status";

function errorCode(error: unknown): Code | undefined {
  return error instanceof ConnectError ? error.code : undefined;
}

/**
 * One Job, resolved from the `<name>-<id>` URL segment (ADR-0124): looked up by id, and a
 * stale name is replaced by the canonical one in place. Its tabs are child routes.
 */
export function JobDetail({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const location = useLocation();
  const { job: param } = useParams();
  const { projectId, environmentId } = useCurrentProject();
  const paths = useScopePaths();
  const jobId = parseScopedParam(param);

  const jobQuery = useQuery({
    queryKey: ["job", projectId, environmentId, jobId],
    queryFn: async () => await apiClients.jobAdmin.getJob({ projectId, environmentId, jobId: jobId as string }),
    enabled: jobId !== null,
  });
  useLiveRefetch(jobQuery, { isPending: isJobPending, notificationKeys: ["job_id"] });

  const runMutation = useMutation({
    mutationFn: async () => await apiClients.jobAdmin.runJob({ projectId, environmentId, jobId: jobId as string }),
    onSuccess: (response) => {
      toast({ title: t("jobs.runStarted", { name: response.runName }) });
      return invalidateJobs(queryClient);
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("jobs.runFailed")), variant: "destructive" }),
  });

  if (jobId === null) return <NotFoundPage />;
  if (jobQuery.isError) {
    const code = errorCode(jobQuery.error);
    if (code === Code.NotFound) return <NotFoundPage />;
    if (code === Code.PermissionDenied) return <ForbiddenPage />;
    return <LoadFailedPage onRetry={() => void jobQuery.refetch()} />;
  }
  const job = jobQuery.data;
  if (!job) return <Skeleton className="m-8 h-8 w-64" />;

  const canonical = formatScopedParam(jobTitle(job), job.jobId);
  if (param !== canonical) {
    const pathname = location.pathname
      .split("/")
      .map((segment) => (segment === param ? canonical : segment))
      .join("/");
    return <Navigate to={{ pathname, search: location.search, hash: location.hash }} replace />;
  }

  const context: JobDetailContext = { job, apiClients };

  return (
    <div className="p-8">
      <PageHeader
        breadcrumbs={
          <Link to={paths.environment("jobs")} className="text-sm text-muted-foreground hover:text-foreground">
            ← {t("jobs.title")}
          </Link>
        }
        title={jobTitle(job)}
        description={job.name}
        actions={
          <>
            <JobStatusBadge job={job} />
            <Button variant="outline" disabled={runMutation.isPending} onClick={() => runMutation.mutate()}>
              {t("jobs.run")}
            </Button>
          </>
        }
      />
      <RouteTabs
        label={t("jobs.tabs.label")}
        tabs={[
          { to: ".", label: t("jobs.tabs.overview") },
          { to: "runs", label: t("jobs.tabs.runs") },
          { to: "logs", label: t("jobs.tabs.logs") },
          { to: "settings", label: t("jobs.tabs.settings") },
        ]}
      />
      <div className="pt-6">
        <Outlet context={context} />
      </div>
    </div>
  );
}
