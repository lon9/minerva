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
import { invalidateKVStores, type KVDetailContext } from "./kv-context";
import { KVStatusBadge } from "./kv-status";
import { isInFlight } from "./model";

function errorCode(error: unknown): Code | undefined {
  return error instanceof ConnectError ? error.code : undefined;
}

/**
 * One KVStore, resolved from the `<name>-<id>` URL segment (ADR-0124): looked up by id, and a
 * stale name is replaced by the canonical one in place. Its tabs are child routes rendered
 * through the Outlet.
 */
export function KVDetail({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const location = useLocation();
  const queryClient = useQueryClient();
  const { kv: param } = useParams();
  const { projectId, environmentId } = useCurrentProject();
  const paths = useScopePaths();
  const kvId = parseScopedParam(param);

  const storeQuery = useQuery({
    queryKey: ["kv-store", projectId, environmentId, kvId],
    queryFn: async () => await apiClients.kvAdmin.getKVStore({ projectId, environmentId, kvStoreId: kvId as string }),
    enabled: kvId !== null,
  });
  useLiveRefetch(storeQuery, { isPending: isInFlight, notificationKeys: ["kv_store_id"] });

  const [confirmingStop, setConfirmingStop] = useState(false);

  const powerMutation = useMutation({
    mutationFn: async (stop: boolean) => {
      const request = { projectId, environmentId, kvStoreId: kvId as string };
      return stop ? await apiClients.kvAdmin.stopKVStore(request) : await apiClients.kvAdmin.startKVStore(request);
    },
    onSuccess: () => invalidateKVStores(queryClient),
    onError: (error) => toast({ title: getErrorMessage(error, t("kv.power.failed")), variant: "destructive" }),
  });

  if (kvId === null) return <NotFoundPage />;
  if (storeQuery.isError) {
    const code = errorCode(storeQuery.error);
    if (code === Code.NotFound) return <NotFoundPage />;
    if (code === Code.PermissionDenied) return <ForbiddenPage />;
    return <LoadFailedPage onRetry={() => void storeQuery.refetch()} />;
  }
  const store = storeQuery.data;
  if (!store) return <Skeleton className="m-8 h-8 w-64" />;

  const canonical = formatScopedParam(store.displayName, store.kvStoreId);
  if (param !== canonical) {
    const pathname = location.pathname
      .split("/")
      .map((segment) => (segment === param ? canonical : segment))
      .join("/");
    return <Navigate to={{ pathname, search: location.search, hash: location.hash }} replace />;
  }

  const context: KVDetailContext = { store, apiClients };

  return (
    <div className="p-8">
      <PageHeader
        breadcrumbs={
          <Link to={paths.environment("kv")} className="text-sm text-muted-foreground hover:text-foreground">
            ← {t("kv.title")}
          </Link>
        }
        title={store.displayName}
        actions={
          <div className="flex items-center gap-3">
            <KVStatusBadge store={store} />
            <Button
              variant="outline"
              disabled={powerMutation.isPending}
              onClick={() => (store.suspended ? powerMutation.mutate(false) : setConfirmingStop(true))}
            >
              {store.suspended ? t("kv.power.start") : t("kv.power.stop")}
            </Button>
          </div>
        }
      />
      <RouteTabs
        label={t("kv.tabs.label")}
        tabs={[
          { to: ".", label: t("kv.tabs.overview") },
          { to: "connection", label: t("kv.tabs.connection") },
          { to: "settings", label: t("kv.tabs.settings") },
        ]}
      />
      <div className="pt-6">
        <Outlet context={context} />
      </div>
      <ConfirmDialog
        open={confirmingStop}
        onOpenChange={setConfirmingStop}
        title={t("kv.power.stopConfirm.title")}
        description={t("kv.power.stopConfirm.description", { name: store.displayName })}
        confirmLabel={t("kv.power.stop")}
        cancelLabel={t("common.cancel")}
        pending={powerMutation.isPending}
        onConfirm={() => powerMutation.mutate(true, { onSettled: () => setConfirmingStop(false) })}
      />
    </div>
  );
}
