import type { Client } from "../client.js";
import { AiService } from "../gen/paas/ai/v1/ai_pb.js";
import type { PollOptions } from "../poll.js";
import { waitAiRun } from "./aiRun.js";
import type { In } from "./util.js";

/** 1:1 wrapper over AiService (BYOK credentials, usage, failure analysis, chat). Operator credentials are left out. */
export function aiClient(client: Client) {
  const svc = client.service(AiService);
  const getRun = (projectId: string) => (runId: string, signal?: AbortSignal) =>
    svc.getAiRun({ projectId, aiRunId: runId }, { signal });
  return {
    createAiCredential: (req: In<typeof svc.createAiCredential>) => svc.createAiCredential(req),
    updateAiCredential: (req: In<typeof svc.updateAiCredential>) => svc.updateAiCredential(req),
    deleteAiCredential: async (req: In<typeof svc.deleteAiCredential>): Promise<void> => {
      await svc.deleteAiCredential(req);
    },
    setAiCredentialEnabled: (req: In<typeof svc.setAiCredentialEnabled>) => svc.setAiCredentialEnabled(req),
    getAiCredential: (req: In<typeof svc.getAiCredential>) => svc.getAiCredential(req),
    listAiCredentials: async (req: In<typeof svc.listAiCredentials>) => (await svc.listAiCredentials(req)).credentials,
    verifyAiCredential: (req: In<typeof svc.verifyAiCredential>) => svc.verifyAiCredential(req),
    getEffectiveAiCredential: (req: In<typeof svc.getEffectiveAiCredential>) => svc.getEffectiveAiCredential(req),
    getAiUsage: (req: In<typeof svc.getAiUsage>) => svc.getAiUsage(req),
    /** Starts an analysis and waits for its result, which can take minutes. */
    analyzeFailure: async (req: In<typeof svc.analyzeFailure>, poll: PollOptions = {}) => {
      const started = await svc.analyzeFailure(req, { signal: poll.signal });
      const run = await waitAiRun(started, getRun(req.projectId ?? ""), poll);
      if (run.result.case !== "analysis") throw new Error("the run holds no analysis");
      return run.result.value;
    },
    /** Server stream of chat events; aborting `signal` or leaving the loop closes it. */
    chat: (req: In<typeof svc.chat>, signal?: AbortSignal) => svc.chat(req, { signal }),
    /** Starts a design and waits for its result, which can take minutes. */
    designArchitecture: async (req: In<typeof svc.designArchitecture>, poll: PollOptions = {}) => {
      const started = await svc.designArchitecture(req, { signal: poll.signal });
      const run = await waitAiRun(started, getRun(req.projectId ?? ""), poll);
      if (run.result.case !== "design") throw new Error("the run holds no design");
      return run.result.value;
    },
  };
}

export type AiClient = ReturnType<typeof aiClient>;
