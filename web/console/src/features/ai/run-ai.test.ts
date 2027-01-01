import { type ApiClients, ResourcePhase } from "@minerva/api-client";
import { describe, expect, it, vi } from "vitest";

import { waitForAiRun } from "./run-ai";

const running = { aiRunId: "r1", status: { phase: ResourcePhase.IN_PROGRESS }, result: { case: undefined } } as never;
const clients = (getAiRun: ReturnType<typeof vi.fn>) => ({ ai: { getAiRun } }) as unknown as ApiClients;

describe("waitForAiRun", () => {
  it("reads the run until it settles", async () => {
    const done = { status: { phase: ResourcePhase.AVAILABLE }, result: { case: "analysis", value: {} } };
    const getAiRun = vi.fn().mockResolvedValueOnce(running).mockResolvedValueOnce(done);

    await expect(waitForAiRun(clients(getAiRun), "p", running, undefined, 1)).resolves.toBe(done);
    expect(getAiRun.mock.calls[0][0]).toEqual({ projectId: "p", aiRunId: "r1" });
  });

  it("rejects a failed run with its message", async () => {
    const failed = { status: { phase: ResourcePhase.FAILED, message: "usage limit" }, result: { case: undefined } };

    await expect(waitForAiRun(clients(vi.fn()), "p", failed as never)).rejects.toThrow("usage limit");
  });

  it("stops waiting when aborted", async () => {
    const abort = new AbortController();
    abort.abort();
    const getAiRun = vi.fn();

    await expect(waitForAiRun(clients(getAiRun), "p", running, abort.signal, 1)).rejects.toThrow();
    expect(getAiRun).not.toHaveBeenCalled();
  });
});
