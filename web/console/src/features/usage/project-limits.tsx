import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { useQueries } from "@tanstack/react-query";
import React from "react";
import { useCurrentProject } from "../../lib/current-project-context";

export interface LimitRow {
  resource: string;
  used: number;
  limit: number;
}

/** Display order and label key of the limits a user can act on (IMP-48). */
const LIMIT_LABEL_KEYS: Record<string, string> = {
  topics: "projectLimits.topics",
  subscriptions: "projectLimits.subscriptions",
  custom_domains: "projectLimits.customDomains",
  buckets: "projectLimits.buckets",
};

interface LimitsResponse {
  limits: readonly LimitRow[];
}

/**
 * Reads GetLimits from Pub/Sub, Routing and Storage. A limit is a hint, so a service that is
 * off for the Project or not readable by the caller is left out instead of failing the section.
 */
export function useProjectLimits(apiClients: ApiClients): { rows: LimitRow[]; isPending: boolean } {
  const { projectId } = useCurrentProject();
  const sources: Array<[string, () => Promise<LimitsResponse>]> = [
    ["pubsub", async () => await apiClients.pubsub.getLimits({ projectId })],
    ["routing", async () => await apiClients.routing.getLimits({ projectId })],
    ["storage", async () => await apiClients.storageAdmin.getLimits({ projectId })],
  ];
  const results = useQueries({
    queries: sources.map(([service, queryFn]) => ({
      queryKey: ["project-limits", projectId, service],
      queryFn,
      enabled: projectId !== "",
      retry: false,
    })),
  });
  const rows = results
    .flatMap((result) => result.data?.limits ?? [])
    .filter((row) => row.resource in LIMIT_LABEL_KEYS)
    .sort(
      (a, b) => Object.keys(LIMIT_LABEL_KEYS).indexOf(a.resource) - Object.keys(LIMIT_LABEL_KEYS).indexOf(b.resource),
    );
  return { rows, isPending: results.some((result) => result.isPending) };
}

export function ProjectLimitsList({ rows }: { rows: readonly LimitRow[] }): React.ReactElement {
  const { t } = useTranslation();
  return (
    <dl className="grid gap-3">
      {rows.map((row) => (
        <div key={row.resource} className="flex items-baseline justify-between gap-3">
          <dt className="text-sm text-muted-foreground">{t(LIMIT_LABEL_KEYS[row.resource])}</dt>
          <dd className="text-lg font-semibold tabular-nums">{`${row.used} / ${row.limit}`}</dd>
        </div>
      ))}
    </dl>
  );
}
