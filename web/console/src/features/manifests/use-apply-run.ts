import { type ApiClients, getErrorMessage, type PlanManifestResponse, type ResourceResult } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { addSecretValues, SecretVersionTakenError } from "./add-secret-values";

export interface ApplyRun {
  running: boolean;
  results: ResourceResult[];
  converged: boolean;
  /** Why something is left to do; empty when everything was applied. */
  problem: string;
}

const IDLE: ApplyRun = { running: false, results: [], converged: false, problem: "" };

interface Options {
  apiClients: ApiClients;
  projectId: string;
  refreshSession: () => Promise<unknown>;
}

interface Request {
  plan: PlanManifestResponse;
  values: Record<string, string>;
  environment: string;
  source: ManifestSource;
  marker: string;
}

/** What was reviewed: pasted text, or a template and its parameter values. */
export interface ManifestSource {
  manifest: string;
  template?: { templateId: string; version: number; parameters: Record<string, string> };
}

/** One apply: fresh token, secret values, then the streamed apply itself. */
export function useApplyRun({ apiClients, projectId, refreshSession }: Options) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [state, setState] = useState<ApplyRun>(IDLE);

  // Leaving the screen ends the stream, and the server stops applying.
  const abort = useRef(new AbortController());
  useEffect(() => {
    abort.current = new AbortController();
    return () => abort.current.abort();
  }, []);

  const start = useCallback(
    async ({ plan, values, environment, source, marker }: Request) => {
      setState({ ...IDLE, running: true });
      let results: ResourceResult[] = [];
      let converged = false;
      let problem = "";
      try {
        await refreshSession();
        await addSecretValues(apiClients, projectId, plan.missingSecrets, values, marker);
        const stream = apiClients.manifest.applyManifest(
          { projectId, environment, ...source, planHash: plan.planHash },
          { signal: abort.current.signal },
        );
        let finished = false;
        for await (const { event } of stream) {
          if (event.case === "result") {
            results = [...results, event.value];
            setState((s) => ({ ...s, results }));
          } else if (event.case === "finished") {
            finished = true;
            converged = event.value.converged;
            problem = event.value.message;
          }
        }
        if (!finished) problem = t("manifests.applyFailed");
      } catch (error) {
        problem =
          error instanceof SecretVersionTakenError
            ? t("manifests.secretVersionTaken", {
                name: error.secretName,
                expected: error.expected,
                actual: error.actual,
              })
            : getErrorMessage(error, t("manifests.applyFailed"));
      }
      setState({ running: false, results, converged, problem });
      // Whatever was written shows on the other screens.
      void queryClient.invalidateQueries();
    },
    [apiClients, projectId, refreshSession, queryClient, t],
  );

  const reset = useCallback(() => setState(IDLE), []);

  return { ...state, start, reset };
}
