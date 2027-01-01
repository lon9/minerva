import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { useQuery } from "@tanstack/react-query";
import React from "react";

interface EnvironmentDeleteImpactProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
}

interface Count {
  readonly count: number;
  /** True when the first page was full and more items exist. */
  readonly hasMore: boolean;
  readonly protectedCount: number;
}

const FETCH_OPTIONS = { staleTime: 0, retry: false } as const;

function hasNextPage(token: string | undefined): boolean {
  return token !== undefined && token !== "";
}

/**
 * What deleting an Environment takes with it (IMP-54 b). Deleting the Environment removes its
 * Namespace, so its Applications, Functions and Databases go too, and a Database with deletion
 * protection makes the server refuse the deletion. The list RPCs return no total, so this counts
 * the first page and marks the number with "+" when there is more. A kind whose list fails (the
 * service is not enabled, or no permission) is left out rather than shown as zero.
 */
export function EnvironmentDeleteImpact({
  apiClients,
  projectId,
  environmentId,
}: EnvironmentDeleteImpactProps): React.ReactElement | null {
  const { t } = useTranslation();
  const request = { projectId, environmentId };

  const applications = useQuery({
    queryKey: ["environment-delete-impact", "applications", environmentId],
    queryFn: async (): Promise<Count> => {
      const res = await apiClients.applicationAdmin.listApplications(request);
      return { count: res.applications.length, hasMore: hasNextPage(res.nextPageToken), protectedCount: 0 };
    },
    ...FETCH_OPTIONS,
  });
  const functions = useQuery({
    queryKey: ["environment-delete-impact", "functions", environmentId],
    queryFn: async (): Promise<Count> => {
      const res = await apiClients.functionAdmin.listFunctions(request);
      return { count: res.functions.length, hasMore: hasNextPage(res.nextPageToken), protectedCount: 0 };
    },
    ...FETCH_OPTIONS,
  });
  const databases = useQuery({
    queryKey: ["environment-delete-impact", "databases", environmentId],
    queryFn: async (): Promise<Count> => {
      const res = await apiClients.databaseAdmin.listDatabases(request);
      return {
        count: res.databases.length,
        hasMore: hasNextPage(res.nextPageToken),
        protectedCount: res.databases.filter((database) => database.deletionProtection).length,
      };
    },
    ...FETCH_OPTIONS,
  });

  const queries = [applications, functions, databases];
  if (queries.some((query) => query.isPending)) {
    return <p className="text-sm text-muted-foreground">{t("environmentList.contentsLoading")}</p>;
  }

  const parts: string[] = [];
  const addPart = (count: Count | undefined, key: string): void => {
    if (count === undefined || count.count === 0) return;
    const label = t(key, { count: count.count });
    parts.push(count.hasMore ? t("environmentList.contentsMore", { label }) : label);
  };
  addPart(applications.data, "environmentList.contentsApplication");
  addPart(functions.data, "environmentList.contentsFunction");
  addPart(databases.data, "environmentList.contentsDatabase");

  const protectedCount = databases.data?.protectedCount ?? 0;
  const allKnown = queries.every((query) => query.data !== undefined);

  if (parts.length === 0 && !allKnown) return null;
  return (
    <div className="space-y-1 text-sm">
      <p>
        {parts.length === 0
          ? t("environmentList.contentsEmpty")
          : t("environmentList.contentsIntro", { summary: parts.join(", ") })}
      </p>
      {protectedCount > 0 && (
        <p className="font-medium text-destructive">
          {t("environmentList.contentsProtected", { count: protectedCount })}
        </p>
      )}
    </div>
  );
}
