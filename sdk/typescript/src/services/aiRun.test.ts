import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";

import { AiRunSchema } from "../gen/paas/ai/v1/ai_pb.js";
import { ResourcePhase } from "../gen/paas/common/v1/status_pb.js";
import { waitAiRun } from "./aiRun.js";

const running = create(AiRunSchema, { aiRunId: "r1", status: { phase: ResourcePhase.IN_PROGRESS } });

describe("waitAiRun", () => {
  it("reads the run until it settles", async () => {
    const done = create(AiRunSchema, {
      aiRunId: "r1",
      status: { phase: ResourcePhase.AVAILABLE },
      result: { case: "analysis", value: { summary: "s" } },
    });
    const replies = [running, done];
    const asked: string[] = [];

    const got = await waitAiRun(
      running,
      async (id) => {
        asked.push(id);
        return replies.shift()!;
      },
      { intervalMs: 1 },
    );

    expect(got.result.case).toBe("analysis");
    expect(asked).toEqual(["r1", "r1"]);
  });

  it("rejects a failed run with the code its reason names", async () => {
    const failed = create(AiRunSchema, {
      status: { phase: ResourcePhase.FAILED, reason: "ResourceExhausted", message: "limit" },
    });

    const err = await waitAiRun(failed, async () => failed).catch((e: unknown) => e);

    expect(ConnectError.from(err).code).toBe(Code.ResourceExhausted);
  });
});
