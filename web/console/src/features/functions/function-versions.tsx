import { type ApiClients, type FunctionVersion, getErrorMessage, ResourcePhase } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useTableLabels } from "@minerva/shell";
import {
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  DataTable,
  type DataTableColumn,
  StatusBadge,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useLiveRefetch } from "../../lib/live-refetch";
import { isSettled, phaseTone } from "../../lib/resource-status";
import { invalidateFunctions } from "./function-context";
import { FunctionDeployForm } from "./function-deploy-form";
import { FunctionSourceEditor } from "./function-source-editor";

interface FunctionVersionsProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  functionId: string;
  name: string;
  activeVersionRef: string;
}

// Label keys by the server's phase (ADR-0136); a retired version reads "superseded".
function versionLabelKey(version: FunctionVersion): string {
  switch (version.status?.phase) {
    case ResourcePhase.IN_PROGRESS:
      return "pending";
    case ResourcePhase.AVAILABLE:
      return "ready";
    case ResourcePhase.FAILED:
      return "failed";
    case ResourcePhase.STOPPED:
      return "superseded";
    default:
      return "unknown";
  }
}

// A version is still rolling out until its status settles (ADR-0102).
const isRollingOut = (version: FunctionVersion): boolean => !isSettled(version.status);

export function FunctionVersions({
  apiClients,
  projectId,
  environmentId,
  functionId,
  name,
  activeVersionRef,
}: FunctionVersionsProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const tableLabels = useTableLabels(t("functions.tabs.versions"));
  // The source editor: undefined = closed, "" = the running version, otherwise that version.
  const [editingVersion, setEditingVersion] = useState<string | undefined>(undefined);

  const versionsQuery = useQuery({
    queryKey: ["function-versions", projectId, environmentId, functionId],
    queryFn: async () => await apiClients.functionAdmin.listFunctionVersions({ projectId, environmentId, functionId }),
  });
  useLiveRefetch(versionsQuery, {
    isPending: (data) => data.versions.some(isRollingOut),
    notificationKeys: ["function_id", "function_version_id"],
  });

  const activateMutation = useMutation({
    mutationFn: async (versionId: string) =>
      await apiClients.functionAdmin.activateFunctionVersion({
        projectId,
        environmentId,
        functionId,
        functionVersionId: versionId,
      }),
    onSuccess: () => {
      toast({ title: t("functions.versions.activated") });
      return Promise.all([
        invalidateFunctions(queryClient),
        queryClient.invalidateQueries({ queryKey: ["function-versions", projectId, environmentId, functionId] }),
      ]);
    },
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("functions.versions.activateFailed")), variant: "destructive" }),
  });

  const columns: readonly DataTableColumn<FunctionVersion>[] = [
    { id: "version", header: t("functions.versions.columns.version"), cell: (row) => row.functionVersionId },
    { id: "build", header: t("functions.versions.columns.build"), cell: (row) => row.buildId },
    {
      id: "phase",
      header: t("functions.versions.columns.phase"),
      cell: (row) => {
        return (
          <StatusBadge tone={phaseTone(row.status)}>
            {t(`functions.versions.phase.${versionLabelKey(row)}`)}
          </StatusBadge>
        );
      },
    },
    {
      id: "actions",
      header: t("functions.versions.columns.actions"),
      cell: (row) => (
        <div className="flex items-center gap-2">
          {row.functionVersionId === activeVersionRef ? (
            <span className="text-sm text-muted-foreground">{t("functions.versions.active")}</span>
          ) : (
            <Button
              size="sm"
              variant="outline"
              aria-label={t("functions.versions.activateLabel", { id: row.functionVersionId })}
              disabled={activateMutation.isPending}
              onClick={() => activateMutation.mutate(row.functionVersionId)}
            >
              {t("functions.versions.activate")}
            </Button>
          )}
          <Button
            size="sm"
            variant="ghost"
            aria-label={t("functions.versions.sourceLabel", { id: row.functionVersionId })}
            onClick={() => setEditingVersion(row.functionVersionId)}
          >
            {t("functions.versions.source")}
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div className="grid gap-6">
      {editingVersion === undefined ? (
        <div>
          <Button type="button" variant="outline" onClick={() => setEditingVersion("")}>
            {t("functions.versions.editSource")}
          </Button>
        </div>
      ) : (
        <FunctionSourceEditor
          // A different version is a different editor state, not an edit of the same one.
          key={editingVersion}
          apiClients={apiClients}
          projectId={projectId}
          environmentId={environmentId}
          functionId={functionId}
          name={name}
          versionId={editingVersion === "" ? undefined : editingVersion}
          onClose={() => setEditingVersion(undefined)}
        />
      )}

      <Card>
        <CardHeader>
          <CardTitle>{t("functions.deploy.title")}</CardTitle>
        </CardHeader>
        <CardContent className="pt-3">
          <FunctionDeployForm
            apiClients={apiClients}
            projectId={projectId}
            environmentId={environmentId}
            functionId={functionId}
          />
        </CardContent>
      </Card>

      {versionsQuery.isError ? (
        <LoadError
          title={t("functions.versions.loadFailed")}
          error={versionsQuery.error}
          onRetry={() => versionsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={versionsQuery.data?.versions ?? []}
          getRowId={(row) => row.functionVersionId}
          labels={tableLabels}
          loading={versionsQuery.isPending}
          emptyState={<p className="py-4 text-center text-sm text-muted-foreground">{t("functions.versions.empty")}</p>}
        />
      )}
    </div>
  );
}
