import { Code, ConnectError } from "@connectrpc/connect";

import type { AiRun } from "../gen/paas/ai/v1/ai_pb.js";
import { ResourcePhase } from "../gen/paas/common/v1/status_pb.js";
import { type PollOptions, pollUntil } from "../poll.js";
import { isSettled } from "../status.js";

/**
 * Waits for a started analysis or design and returns it. A failed run rejects with the ConnectError its reason names
 * (Unknown when the reason is not a code); aborting `poll.signal` ends the wait, not the run.
 */
export async function waitAiRun(
  started: AiRun,
  get: (runId: string, signal?: AbortSignal) => Promise<AiRun>,
  poll: PollOptions = {},
): Promise<AiRun> {
  const run = isSettled(started.status)
    ? started
    : await pollUntil(
        (signal) => get(started.aiRunId, signal),
        (r) => isSettled(r.status),
        poll,
      );
  if (run.status?.phase === ResourcePhase.FAILED || run.result.case === undefined) {
    const code = Code[(run.status?.reason ?? "") as keyof typeof Code];
    throw new ConnectError(run.status?.message ?? "", typeof code === "number" ? code : Code.Unknown);
  }
  return run;
}
