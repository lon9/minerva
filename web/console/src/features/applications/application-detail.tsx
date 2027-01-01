import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { NotFoundPage } from "@minerva/shell";
import { Button, ConfirmDialog, PageHeader, Skeleton, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link, Navigate, Outlet, useLocation, useParams } from "react-router-dom";
import { ForbiddenPage, LoadFailedPage } from "../../app/scope/error-pages";
import { useCurrentProject } from "../../lib/current-project-context";
import { HostnameLink } from "../../lib/hostname-link";
import { useLiveRefetch } from "../../lib/live-refetch";
import { RouteTabs } from "../../lib/route-tabs";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam, parseScopedParam } from "../../lib/routing/scoped-id";
import { AnalyzeFailureDialog } from "../ai/analyze-failure-dialog";
import { useAiAvailable } from "../ai/use-ai-available";
import { type ApplicationDetailContext, invalidateApplications } from "./application-context";
import { ApplicationFailureAlert } from "./application-failure-alert";
import { ApplicationStatusBadge, isNotReady, isProvisioning } from "./application-status";

function errorCode(error: unknown): Code | undefined {
  return error instanceof ConnectError ? error.code : undefined;
}

/**
 * One Application, resolved from the `<name>-<id>` URL segment (ADR-0124):
 * looked up by id, and a stale name is replaced by the canonical one in place.
 * Its tabs are child routes rendered through the Outlet.
 */
export function ApplicationDetail({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const location = useLocation();
  const { app: param } = useParams();
  const { projectId, environmentId } = useCurrentProject();
  const paths = useScopePaths();
  const applicationId = parseScopedParam(param);
  const [analyzeOpen, setAnalyzeOpen] = useState(false);
  const [confirmingSuspend, setConfirmingSuspend] = useState(false);
  const aiAvailable = useAiAvailable(apiClients, projectId);

  const applicationQuery = useQuery({
    queryKey: ["application", projectId, environmentId, applicationId],
    queryFn: async () =>
      await apiClients.applicationAdmin.getApplication({
        projectId,
        environmentId,
        applicationId: applicationId as string,
      }),
    enabled: applicationId !== null,
  });
  useLiveRefetch(applicationQuery, { isPending: isProvisioning, notificationKeys: ["application_id"] });

  const target = { projectId, environmentId, applicationId: applicationId as string };
  const suspendMutation = useMutation({
    mutationFn: async () => await apiClients.applicationAdmin.suspendApplication(target),
    onSuccess: () => {
      toast({ title: t("applications.suspended") });
      return invalidateApplications(queryClient);
    },
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("applications.suspendFailed")), variant: "destructive" }),
  });
  const resumeMutation = useMutation({
    mutationFn: async () => await apiClients.applicationAdmin.resumeApplication(target),
    onSuccess: () => {
      toast({ title: t("applications.resumed") });
      return invalidateApplications(queryClient);
    },
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("applications.resumeFailed")), variant: "destructive" }),
  });

  if (applicationId === null) return <NotFoundPage />;
  if (applicationQuery.isError) {
    const code = errorCode(applicationQuery.error);
    if (code === Code.NotFound) return <NotFoundPage />;
    if (code === Code.PermissionDenied) return <ForbiddenPage />;
    return <LoadFailedPage onRetry={() => void applicationQuery.refetch()} />;
  }
  const application = applicationQuery.data;
  if (!application) return <Skeleton className="m-8 h-8 w-64" />;

  const canonical = formatScopedParam(application.displayName, application.applicationId);
  if (param !== canonical) {
    const pathname = location.pathname
      .split("/")
      .map((segment) => (segment === param ? canonical : segment))
      .join("/");
    return <Navigate to={{ pathname, search: location.search, hash: location.hash }} replace />;
  }

  const busy = suspendMutation.isPending || resumeMutation.isPending;
  const context: ApplicationDetailContext = { application, apiClients };

  return (
    <div className="p-8">
      <PageHeader
        breadcrumbs={
          <Link to={paths.environment("applications")} className="text-sm text-muted-foreground hover:text-foreground">
            ← {t("applications.title")}
          </Link>
        }
        title={application.displayName}
        description={application.hostname ? <HostnameLink hostname={application.hostname} /> : undefined}
        actions={
          <>
            <ApplicationStatusBadge application={application} />
            {aiAvailable && isNotReady(application) && (
              <Button variant="outline" onClick={() => setAnalyzeOpen(true)}>
                {t("ai.analyzeButton")}
              </Button>
            )}
            {application.suspended ? (
              <Button variant="outline" disabled={busy} onClick={() => resumeMutation.mutate()}>
                {t("applications.resume")}
              </Button>
            ) : (
              <Button variant="outline" disabled={busy} onClick={() => setConfirmingSuspend(true)}>
                {t("applications.suspend")}
              </Button>
            )}
          </>
        }
      />
      <ApplicationFailureAlert application={application} />
      <RouteTabs
        label={t("applications.tabs.label")}
        tabs={[
          { to: ".", label: t("applications.tabs.overview") },
          { to: "releases", label: t("applications.tabs.releases") },
          { to: "logs", label: t("applications.tabs.logs") },
          { to: "metrics", label: t("applications.tabs.metrics") },
          { to: "settings", label: t("applications.tabs.settings") },
        ]}
      />
      <div className="pt-6">
        <Outlet context={context} />
      </div>
      <ConfirmDialog
        open={confirmingSuspend}
        onOpenChange={setConfirmingSuspend}
        title={t("applications.suspendConfirm.title")}
        description={t("applications.suspendConfirm.description", { name: application.displayName })}
        confirmLabel={t("applications.suspend")}
        cancelLabel={t("common.cancel")}
        pending={suspendMutation.isPending}
        onConfirm={() => suspendMutation.mutate(undefined, { onSettled: () => setConfirmingSuspend(false) })}
      />
      <AnalyzeFailureDialog
        apiClients={apiClients}
        projectId={projectId}
        environmentId={environmentId}
        target={analyzeOpen ? { case: "applicationId", value: application.applicationId } : null}
        onClose={() => setAnalyzeOpen(false)}
      />
    </div>
  );
}
