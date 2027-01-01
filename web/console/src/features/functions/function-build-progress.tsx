import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button } from "@minerva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useEffect, useState } from "react";
import { useLiveRefetch } from "../../lib/live-refetch";
import { BuildLogs } from "../builds/build-logs";
import { BuildPhaseBadge, failureReason, isBuildInFlight } from "../builds/build-phase";

interface FunctionBuildProgressProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  functionId: string;
  buildId: string;
}

// FunctionBuildProgress follows the Build that a DeployFunction started, so the
// user sees it run instead of waiting for a version to appear: a FunctionVersion
// only exists once the build has succeeded.
export function FunctionBuildProgress({
  apiClients,
  projectId,
  environmentId,
  functionId,
  buildId,
}: FunctionBuildProgressProps): React.ReactElement {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [logsOpen, setLogsOpen] = useState(false);

  const buildQuery = useQuery({
    queryKey: ["build", projectId, environmentId, buildId],
    queryFn: async () => await apiClients.buildAdmin.getBuild({ projectId, environmentId, buildId }),
  });
  useLiveRefetch(buildQuery, { isPending: isBuildInFlight, notificationKeys: ["build_id"] });

  const build = buildQuery.data;
  const finished = build !== undefined && !isBuildInFlight(build);
  useEffect(() => {
    if (!finished) return;
    void queryClient.invalidateQueries({ queryKey: ["function-versions", projectId, environmentId, functionId] });
  }, [finished, queryClient, projectId, environmentId, functionId]);

  const reason = build ? failureReason(build) : "";
  return (
    <div role="status" className="grid gap-2 rounded-md border p-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-muted-foreground">{t("functions.build.started", { id: buildId })}</span>
        {build && <BuildPhaseBadge build={build} />}
        {build?.logsRef && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            aria-expanded={logsOpen}
            onClick={() => setLogsOpen((open) => !open)}
          >
            {t("builds.logs.open")}
          </Button>
        )}
      </div>
      {buildQuery.isError && (
        <p className="text-destructive">{getErrorMessage(buildQuery.error, t("builds.loadFailed"))}</p>
      )}
      {reason !== "" && <p className="text-destructive">{reason}</p>}
      {logsOpen && (
        <BuildLogs apiClients={apiClients} projectId={projectId} environmentId={environmentId} buildId={buildId} />
      )}
    </div>
  );
}
