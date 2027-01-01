import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";

import { waitForAiRun } from "./run-ai";

export type AnalyzeTarget =
  { case: "buildId"; value: string } | { case: "releaseId"; value: string } | { case: "applicationId"; value: string };

interface AnalyzeFailureDialogProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  /** The failed resource to analyze; null keeps the dialog closed. */
  target: AnalyzeTarget | null;
  onClose: () => void;
}

export function AnalyzeFailureDialog({
  apiClients,
  projectId,
  environmentId,
  target,
  onClose,
}: AnalyzeFailureDialogProps): React.ReactElement {
  const { t } = useTranslation();
  const { data, error, isPending } = useQuery({
    queryKey: ["ai", "analyze", projectId, environmentId, target?.case, target?.value],
    // The analysis runs on the server for minutes; closing the dialog stops the waiting, not the run.
    queryFn: async ({ signal }) => {
      const started = await apiClients.ai.analyzeFailure({ projectId, environmentId, target: target ?? undefined });
      const run = await waitForAiRun(apiClients, projectId, started, signal);
      return run.result.case === "analysis" ? run.result.value : null;
    },
    enabled: target !== null,
    retry: false,
    // An analysis spends the project's LLM budget, so it is never re-run on focus or remount.
    staleTime: Infinity,
    gcTime: 0,
  });

  return (
    <Dialog open={target !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent aria-describedby={undefined} className="max-h-[90vh] max-w-2xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t("ai.analyze.title", { id: target?.value })}</DialogTitle>
        </DialogHeader>
        <div className="mt-4 grid gap-4 text-sm">
          {error ? (
            <p role="alert" className="text-destructive">
              {getErrorMessage(error, t("ai.analyze.failed"))}
            </p>
          ) : isPending || !data ? (
            <p className="text-muted-foreground">{t("ai.analyze.running")}</p>
          ) : (
            <>
              <section>
                <h3 className="font-medium">{t("ai.analyze.summary")}</h3>
                <p>{data.summary}</p>
              </section>
              {data.probableCause && (
                <section>
                  <h3 className="font-medium">{t("ai.analyze.probableCause")}</h3>
                  <p>{data.probableCause}</p>
                  <p className="text-muted-foreground">{t("ai.analyze.hypothesis")}</p>
                </section>
              )}
              {data.evidence.length > 0 && (
                <section>
                  <h3 className="font-medium">{t("ai.analyze.evidence")}</h3>
                  {data.evidence.map((e) => (
                    <figure key={`${e.source}:${e.excerpt}`} className="mt-2">
                      <figcaption className="text-xs text-muted-foreground">{e.source}</figcaption>
                      <pre className="overflow-auto whitespace-pre-wrap rounded-md bg-muted p-2 font-mono text-xs">
                        {e.excerpt}
                      </pre>
                    </figure>
                  ))}
                </section>
              )}
              {data.suggestions.length > 0 && (
                <section>
                  <h3 className="font-medium">{t("ai.analyze.suggestions")}</h3>
                  <ul className="list-disc pl-5">
                    {data.suggestions.map((s) => (
                      <li key={s}>{s}</li>
                    ))}
                  </ul>
                </section>
              )}
            </>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
