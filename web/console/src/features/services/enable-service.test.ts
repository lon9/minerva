import { type ApiClients, ResourcePhase } from "@minerva/api-client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ENABLE_POLL_MS, ENABLE_TIMEOUT_MS, enableServiceAndSettle } from "./enable-service";

function clientsReporting(...phases: ResourcePhase[]) {
  const listEnabledServices = vi.fn(async () => ({
    enabledServices: [{ serviceName: "kv", status: { phase: phases.length > 1 ? phases.shift() : phases[0] } }],
  }));
  const enableService = vi.fn().mockResolvedValue({});
  return { clients: { projectAdmin: { enableService, listEnabledServices } } as unknown as ApiClients, enableService };
}

describe("enableServiceAndSettle", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("resolves only once the server reports the service AVAILABLE", async () => {
    const { clients, enableService } = clientsReporting(ResourcePhase.IN_PROGRESS, ResourcePhase.AVAILABLE);
    const done = vi.fn();

    void enableServiceAndSettle(clients, "project-1", "kv").then(done);
    await vi.advanceTimersByTimeAsync(ENABLE_POLL_MS);
    expect(done).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(ENABLE_POLL_MS);

    expect(done).toHaveBeenCalled();
    expect(enableService).toHaveBeenCalledWith({ projectId: "project-1", serviceName: "kv" });
  });

  it("reports a service that never becomes AVAILABLE", async () => {
    const { clients } = clientsReporting(ResourcePhase.IN_PROGRESS);
    const result = expect(enableServiceAndSettle(clients, "project-1", "kv")).rejects.toThrow("not active yet");

    await vi.advanceTimersByTimeAsync(ENABLE_TIMEOUT_MS);

    await result;
  });

  it("fails at once when the server refuses", async () => {
    const enableService = vi.fn().mockRejectedValue(new Error("denied"));
    const clients = { projectAdmin: { enableService } } as unknown as ApiClients;

    await expect(enableServiceAndSettle(clients, "project-1", "kv")).rejects.toThrow("denied");
  });
});
