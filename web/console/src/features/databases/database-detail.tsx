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
import { useLiveRefetch } from "../../lib/live-refetch";
import { RouteTabs } from "../../lib/route-tabs";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam, parseScopedParam } from "../../lib/routing/scoped-id";
import { type DatabaseDetailContext, invalidateDatabases } from "./database-context";
import { DatabaseStatusBadge } from "./database-status";
import { isInFlight } from "./model";

function errorCode(error: unknown): Code | undefined {
  return error instanceof ConnectError ? error.code : undefined;
}

/**
 * One Database, resolved from the `<name>-<id>` URL segment (ADR-0124):
 * looked up by id, and a stale name is replaced by the canonical one in place.
 * Its tabs are child routes rendered through the Outlet.
 */
export function DatabaseDetail({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const location = useLocation();
  const queryClient = useQueryClient();
  const { db: param } = useParams();
  const { projectId, environmentId } = useCurrentProject();
  const paths = useScopePaths();
  const databaseId = parseScopedParam(param);

  const databaseQuery = useQuery({
    queryKey: ["database", projectId, environmentId, databaseId],
    queryFn: async () =>
      await apiClients.databaseAdmin.getDatabase({ projectId, environmentId, databaseId: databaseId as string }),
    enabled: databaseId !== null,
  });
  useLiveRefetch(databaseQuery, { isPending: isInFlight, notificationKeys: ["database_id"] });

  const [confirmingStop, setConfirmingStop] = useState(false);

  const powerMutation = useMutation({
    mutationFn: async (stop: boolean) => {
      const request = { projectId, environmentId, databaseId: databaseId as string };
      return stop
        ? await apiClients.databaseAdmin.stopDatabase(request)
        : await apiClients.databaseAdmin.startDatabase(request);
    },
    onSuccess: () => invalidateDatabases(queryClient),
    onError: (error) => toast({ title: getErrorMessage(error, t("databases.power.failed")), variant: "destructive" }),
  });

  if (databaseId === null) return <NotFoundPage />;
  if (databaseQuery.isError) {
    const code = errorCode(databaseQuery.error);
    if (code === Code.NotFound) return <NotFoundPage />;
    if (code === Code.PermissionDenied) return <ForbiddenPage />;
    return <LoadFailedPage onRetry={() => void databaseQuery.refetch()} />;
  }
  const db = databaseQuery.data;
  if (!db) return <Skeleton className="m-8 h-8 w-64" />;

  const canonical = formatScopedParam(db.displayName, db.databaseId);
  if (param !== canonical) {
    const pathname = location.pathname
      .split("/")
      .map((segment) => (segment === param ? canonical : segment))
      .join("/");
    return <Navigate to={{ pathname, search: location.search, hash: location.hash }} replace />;
  }

  const context: DatabaseDetailContext = { db, apiClients };

  return (
    <div className="p-8">
      <PageHeader
        breadcrumbs={
          <Link to={paths.environment("databases")} className="text-sm text-muted-foreground hover:text-foreground">
            ← {t("databases.title")}
          </Link>
        }
        title={db.displayName}
        actions={
          <div className="flex items-center gap-3">
            <DatabaseStatusBadge db={db} />
            <Button
              variant="outline"
              disabled={powerMutation.isPending}
              onClick={() => (db.suspended ? powerMutation.mutate(false) : setConfirmingStop(true))}
            >
              {db.suspended ? t("databases.power.start") : t("databases.power.stop")}
            </Button>
          </div>
        }
      />
      <RouteTabs
        label={t("databases.tabs.label")}
        tabs={[
          { to: ".", label: t("databases.tabs.overview") },
          { to: "backups", label: t("databases.tabs.backups") },
          { to: "connection", label: t("databases.tabs.connection") },
          { to: "usage", label: t("databases.tabs.usage") },
          { to: "settings", label: t("databases.tabs.settings") },
        ]}
      />
      <div className="pt-6">
        <Outlet context={context} />
      </div>
      <ConfirmDialog
        open={confirmingStop}
        onOpenChange={setConfirmingStop}
        title={t("databases.power.stopConfirm.title")}
        description={t("databases.power.stopConfirm.description", { name: db.displayName })}
        confirmLabel={t("databases.power.stop")}
        cancelLabel={t("common.cancel")}
        pending={powerMutation.isPending}
        onConfirm={() => powerMutation.mutate(true, { onSettled: () => setConfirmingStop(false) })}
      />
    </div>
  );
}
