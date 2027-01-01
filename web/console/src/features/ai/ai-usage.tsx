import { Code, ConnectError } from "@connectrpc/connect";
import type { AiUsageDay, ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError } from "@minerva/shell";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { AI_QUERY_KEY } from "./query-keys";

/** The server's default window; sent explicitly so the heading and the data agree. */
const USAGE_DAYS = 30;

interface AiUsageProps {
  apiClients: ApiClients;
  projectId: string;
}

function dayLabel(day: AiUsageDay): string {
  return day.dayStartTime ? new Date(Number(day.dayStartTime.seconds) * 1000).toISOString().slice(0, 10) : "";
}

export function AiUsage({ apiClients, projectId }: AiUsageProps): React.ReactElement {
  const { t } = useTranslation();
  const query = useQuery({
    queryKey: [AI_QUERY_KEY, "usage", projectId],
    queryFn: async () => await apiClients.ai.getAiUsage({ projectId, days: USAGE_DAYS }),
    // Without ai.usage.read retrying cannot help; other failures get the Retry button.
    retry: false,
  });

  const days = query.data?.days ?? [];
  const totalTokens = days.reduce((sum, d) => sum + d.inputTokens + d.outputTokens, 0n);
  const totalRequests = days.reduce((sum, d) => sum + d.requests, 0n);
  const number = (n: bigint) => n.toLocaleString("en-US");

  return (
    <section className="mt-6 rounded border p-4" aria-label={t("ai.usage.title")}>
      <h2 className="mb-2 font-medium">{t("ai.usage.title")}</h2>
      {query.isError ? (
        ConnectError.from(query.error).code === Code.PermissionDenied ? (
          <p className="text-sm text-muted-foreground">{t("ai.usage.denied")}</p>
        ) : (
          <LoadError title={t("ai.usage.loadFailed")} error={query.error} onRetry={() => query.refetch()} />
        )
      ) : days.length === 0 ? (
        !query.isLoading && <p className="text-sm text-muted-foreground">{t("ai.usage.empty", { days: USAGE_DAYS })}</p>
      ) : (
        <>
          <p className="mb-2 text-sm">
            {t("ai.usage.total", { tokens: number(totalTokens), requests: number(totalRequests) })}
          </p>
          <table className="w-full text-sm">
            <thead>
              <tr className="text-left text-muted-foreground">
                <th scope="col">{t("ai.usage.date")}</th>
                <th scope="col">{t("ai.usage.feature")}</th>
                <th scope="col" className="text-right">
                  {t("ai.usage.inputTokens")}
                </th>
                <th scope="col" className="text-right">
                  {t("ai.usage.outputTokens")}
                </th>
                <th scope="col" className="text-right">
                  {t("ai.usage.requests")}
                </th>
              </tr>
            </thead>
            <tbody>
              {days.map((d) => (
                <tr key={`${dayLabel(d)}/${d.feature}`}>
                  <td>{dayLabel(d)}</td>
                  <td>{d.feature}</td>
                  <td className="text-right">{number(d.inputTokens)}</td>
                  <td className="text-right">{number(d.outputTokens)}</td>
                  <td className="text-right">{number(d.requests)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}
    </section>
  );
}
