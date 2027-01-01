import { type ApiClients, ResourcePhase } from "@minerva/api-client";

import { isSettled } from "../../lib/resource-status";

const POLL_INTERVAL_MS = 2000;

type AiRun = Awaited<ReturnType<ApiClients["ai"]["analyzeFailure"]>>;

/** Reads a started analysis or design until it finishes; a failed run rejects with its message. */
export async function waitForAiRun(
  apiClients: ApiClients,
  projectId: string,
  started: AiRun,
  signal?: AbortSignal,
  intervalMs = POLL_INTERVAL_MS,
): Promise<AiRun> {
  let run = started;
  while (!isSettled(run.status)) {
    await new Promise((resolve) => setTimeout(resolve, intervalMs));
    signal?.throwIfAborted();
    run = await apiClients.ai.getAiRun({ projectId, aiRunId: started.aiRunId }, { signal });
  }
  if (run.status?.phase === ResourcePhase.FAILED || run.result.case === undefined) {
    throw new Error(run.status?.message || "the run failed");
  }
  return run;
}
