import { Code, ConnectError } from "@connectrpc/connect";
import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { NotFoundPage } from "@minerva/shell";
import { PageHeader, Skeleton } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { Link, Navigate, Outlet, useLocation, useParams } from "react-router-dom";
import { ForbiddenPage, LoadFailedPage } from "../../app/scope/error-pages";
import { useCurrentProject } from "../../lib/current-project-context";
import { HostnameLink } from "../../lib/hostname-link";
import { useLiveRefetch } from "../../lib/live-refetch";
import { RouteTabs } from "../../lib/route-tabs";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam, parseScopedParam } from "../../lib/routing/scoped-id";
import type { FunctionDetailContext } from "./function-context";
import { displayNameOf } from "./function-model";
import { FunctionStatusBadge, isProvisioning } from "./function-status";

function errorCode(error: unknown): Code | undefined {
  return error instanceof ConnectError ? error.code : undefined;
}

/**
 * One Function, resolved from the `<name>-<id>` URL segment (ADR-0124):
 * looked up by id, and a stale name is replaced by the canonical one in place.
 * Its tabs are child routes rendered through the Outlet.
 */
export function FunctionDetail({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const location = useLocation();
  const { fn: param } = useParams();
  const { projectId, environmentId } = useCurrentProject();
  const paths = useScopePaths();
  const functionId = parseScopedParam(param);

  const functionQuery = useQuery({
    queryKey: ["function", projectId, environmentId, functionId],
    queryFn: async () =>
      await apiClients.functionAdmin.getFunction({ projectId, environmentId, functionId: functionId as string }),
    enabled: functionId !== null,
  });
  useLiveRefetch(functionQuery, { isPending: isProvisioning, notificationKeys: ["function_id"] });

  if (functionId === null) return <NotFoundPage />;
  if (functionQuery.isError) {
    const code = errorCode(functionQuery.error);
    if (code === Code.NotFound) return <NotFoundPage />;
    if (code === Code.PermissionDenied) return <ForbiddenPage />;
    return <LoadFailedPage onRetry={() => void functionQuery.refetch()} />;
  }
  const fn = functionQuery.data;
  if (!fn) return <Skeleton className="m-8 h-8 w-64" />;

  const canonical = formatScopedParam(displayNameOf(fn), fn.functionId);
  if (param !== canonical) {
    const pathname = location.pathname
      .split("/")
      .map((segment) => (segment === param ? canonical : segment))
      .join("/");
    return <Navigate to={{ pathname, search: location.search, hash: location.hash }} replace />;
  }

  const context: FunctionDetailContext = { fn, apiClients };

  return (
    <div className="p-8">
      <PageHeader
        breadcrumbs={
          <Link to={paths.environment("functions")} className="text-sm text-muted-foreground hover:text-foreground">
            ← {t("functions.title")}
          </Link>
        }
        title={displayNameOf(fn)}
        description={fn.hostname ? <HostnameLink hostname={fn.hostname} /> : undefined}
        actions={<FunctionStatusBadge fn={fn} />}
      />
      <RouteTabs
        label={t("functions.tabs.label")}
        tabs={[
          { to: ".", label: t("functions.tabs.overview") },
          { to: "versions", label: t("functions.tabs.versions") },
          { to: "triggers", label: t("functions.tabs.triggers") },
          { to: "invoke", label: t("functions.tabs.invoke") },
          { to: "logs", label: t("functions.tabs.logs") },
          { to: "settings", label: t("functions.tabs.settings") },
        ]}
      />
      <div className="pt-6">
        <Outlet context={context} />
      </div>
    </div>
  );
}
