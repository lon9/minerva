import type { ApiClients } from "@minerva/api-client";
import { currentLocale, useTranslation } from "@minerva/i18n";
import { PageHeader } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { Outlet, useLocation, useParams } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { RouteTabs } from "../../lib/route-tabs";
import { formatBytes, limitsQueryKey, usageQueryKey } from "./pubsub-model";

/** Shared header of the Topics and Subscriptions lists: project usage, and the tabs between them. */
export function PubSubLayout({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { projectId } = useCurrentProject();
  const usageQuery = useQuery({
    queryKey: usageQueryKey(projectId),
    queryFn: async () => await apiClients.pubsub.getUsage({ projectId }),
    enabled: projectId !== "",
  });
  const usage = usageQuery.data;
  // The limits are a hint: a Project that may not read them still gets the page.
  const limitsQuery = useQuery({
    queryKey: limitsQueryKey(projectId),
    queryFn: async () => await apiClients.pubsub.getLimits({ projectId }),
    enabled: projectId !== "",
    retry: false,
  });
  const limitOf = (resource: string) => limitsQuery.data?.limits.find((l) => l.resource === resource);
  const topicLimit = limitOf("topics");
  const subscriptionLimit = limitOf("subscriptions");
  // PubSubRoutes sits under a splat route, so a relative tab link resolves against the open tab
  // ("subscriptions/subscriptions"). Anchor the links on the path above the splat instead.
  const { pathname } = useLocation();
  const splat = useParams()["*"] ?? "";
  const basePath = pathname.slice(0, pathname.length - splat.length).replace(/\/$/, "");

  return (
    <div className="p-8">
      <PageHeader
        title={t("pubsub.title")}
        description={
          <>
            {usage
              ? t("pubsub.usage", {
                  messages: new Intl.NumberFormat(currentLocale()).format(usage.retainedMessages),
                  bytes: formatBytes(usage.retainedBytes),
                  connections: usage.connections,
                })
              : t("pubsub.description")}
            {topicLimit && subscriptionLimit && (
              <span className="block">
                {t("pubsub.limits", {
                  topicsUsed: topicLimit.used,
                  topicsLimit: topicLimit.limit,
                  subscriptionsUsed: subscriptionLimit.used,
                  subscriptionsLimit: subscriptionLimit.limit,
                })}
              </span>
            )}
          </>
        }
      />
      <RouteTabs
        label={t("pubsub.tabs.label")}
        tabs={[
          { to: basePath, label: t("pubsub.tabs.topics") },
          { to: `${basePath}/subscriptions`, label: t("pubsub.tabs.subscriptions") },
        ]}
      />
      <div className="pt-6">
        <Outlet />
      </div>
    </div>
  );
}
