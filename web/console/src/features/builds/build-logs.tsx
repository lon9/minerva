import { type ApiClients, followBuildLogs, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { useQuery } from "@tanstack/react-query";
import React, { useEffect, useState } from "react";
import { stripAnsi } from "../../lib/ansi";

interface BuildLogsProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  buildId: string;
  // Stream the log of a running Build instead of reading the archived one.
  follow?: boolean;
}

// The server replaces invalid UTF-8 in container output, so the logs arrive as text.

export function BuildLogs(props: BuildLogsProps): React.ReactElement {
  return props.follow ? <FollowedBuildLogs {...props} /> : <ArchivedBuildLogs {...props} />;
}

function FollowedBuildLogs({ apiClients, projectId, environmentId, buildId }: BuildLogsProps): React.ReactElement {
  const [text, setText] = useState("");
  const [error, setError] = useState<unknown>(null);
  const [isPending, setIsPending] = useState(true);

  useEffect(() => {
    const controller = new AbortController();
    setText("");
    setError(null);
    setIsPending(true);
    (async () => {
      for await (const piece of followBuildLogs(
        apiClients.buildAdmin,
        { projectId, environmentId, buildId },
        { signal: controller.signal },
      )) {
        setText((previous) => previous + piece);
        setIsPending(false);
      }
    })()
      .catch((cause: unknown) => {
        if (!controller.signal.aborted) setError(cause);
      })
      .finally(() => {
        if (!controller.signal.aborted) setIsPending(false);
      });
    return () => controller.abort();
  }, [apiClients, projectId, environmentId, buildId]);

  return <LogsView text={text} error={error} isPending={isPending} buildId={buildId} />;
}

function ArchivedBuildLogs({ apiClients, projectId, environmentId, buildId }: BuildLogsProps): React.ReactElement {
  const { data, error, isPending } = useQuery({
    queryKey: ["build-logs", projectId, environmentId, buildId],
    queryFn: async () => await apiClients.buildAdmin.getBuildLogs({ projectId, environmentId, buildId }),
  });

  return <LogsView text={data?.content ?? ""} error={error} isPending={isPending} buildId={buildId} />;
}

function LogsView({
  text,
  error,
  isPending,
  buildId,
}: {
  text: string;
  error: unknown;
  isPending: boolean;
  buildId: string;
}): React.ReactElement {
  const { t } = useTranslation();
  if (error) {
    return (
      <p role="alert" className="text-sm text-destructive">
        {getErrorMessage(error, t("builds.logs.failed"))}
      </p>
    );
  }
  if (isPending) {
    return <p className="text-sm text-muted-foreground">{t("builds.logs.loading")}</p>;
  }
  if (text === "") {
    return <p className="text-sm text-muted-foreground">{t("builds.logs.empty")}</p>;
  }
  return (
    <pre
      role="log"
      className="max-h-[60vh] overflow-auto whitespace-pre-wrap rounded-md bg-muted p-3 font-mono text-xs"
      aria-label={t("builds.logs.title", { id: buildId })}
    >
      {stripAnsi(text)}
    </pre>
  );
}
