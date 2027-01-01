import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { NotFoundPage } from "@minerva/shell";
import { PageHeader, Skeleton, StatusBadge } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { Link, Navigate, useLocation, useParams } from "react-router-dom";
import { ForbiddenPage, LoadFailedPage } from "../../app/scope/error-pages";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam, parseScopedParam } from "../../lib/routing/scoped-id";
import { MessageInspector } from "./message-inspector";
import { isActive, listAllSubscriptions, stateKey, stateTone, subscriptionsQueryKey } from "./pubsub-model";

function errorCode(error: unknown): Code | undefined {
  return error instanceof ConnectError ? error.code : undefined;
}

/** One Topic, resolved from the `<name>-<id>` URL segment (ADR-0124); hosts publishing and peeking at messages. */
export function TopicDetail({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const location = useLocation();
  const { topic: param } = useParams();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const topicId = parseScopedParam(param);

  const topicQuery = useQuery({
    queryKey: ["pubsub-topic", projectId, topicId],
    queryFn: async () => await apiClients.pubsub.getTopic({ projectId, topicId: topicId as string }),
    enabled: topicId !== null,
  });
  const subscriptionsQuery = useQuery({
    queryKey: subscriptionsQueryKey(projectId),
    queryFn: async () => await listAllSubscriptions(apiClients, projectId),
    enabled: topicId !== null,
  });

  if (topicId === null) return <NotFoundPage />;
  if (topicQuery.isError) {
    const code = errorCode(topicQuery.error);
    if (code === Code.NotFound) return <NotFoundPage />;
    if (code === Code.PermissionDenied) return <ForbiddenPage />;
    return <LoadFailedPage onRetry={() => void topicQuery.refetch()} />;
  }
  const topic = topicQuery.data;
  if (!topic) return <Skeleton className="m-8 h-8 w-64" />;

  const canonical = formatScopedParam(topic.name, topic.topicId);
  if (param !== canonical) {
    const pathname = location.pathname
      .split("/")
      .map((segment) => (segment === param ? canonical : segment))
      .join("/");
    return <Navigate to={{ pathname, search: location.search, hash: location.hash }} replace />;
  }

  return (
    <div className="p-8">
      <PageHeader
        breadcrumbs={
          <Link to={paths.project("pubsub")} className="text-sm text-muted-foreground hover:text-foreground">
            ← {t("pubsub.title")}
          </Link>
        }
        title={topic.name}
        actions={
          <StatusBadge tone={stateTone(topic.status)}>{t(`pubsub.state.${stateKey(topic.status)}`)}</StatusBadge>
        }
      />
      {isActive(topic.status) ? (
        <MessageInspector
          apiClients={apiClients}
          projectId={projectId}
          topic={topic}
          subscriptions={subscriptionsQuery.data ?? []}
        />
      ) : (
        <p className="text-sm text-muted-foreground">{t("pubsub.detail.notActive")}</p>
      )}
    </div>
  );
}
