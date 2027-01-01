import { DestinationChannel, Severity } from "@minerva/api-client";
import { describe, expect, it, vi } from "vitest";
import { createDestinationsApi, type DestinationsRpc } from "./destinations-api";

function clientWith(overrides: Record<string, unknown>): DestinationsRpc {
  return overrides as unknown as DestinationsRpc;
}

describe("createDestinationsApi", () => {
  it("creates PLATFORM destinations with no project", async () => {
    const createDestination = vi.fn().mockResolvedValue({});
    const api = createDestinationsApi(clientWith({ createDestination }), "");

    await api.create({
      channel: DestinationChannel.SLACK,
      name: "ops",
      webhookUrl: "https://hooks.slack.com/services/T/B/x",
      eventTypePrefixes: ["alert."],
      minSeverity: Severity.ERROR,
    });

    expect(createDestination).toHaveBeenCalledWith({
      projectId: "",
      channel: DestinationChannel.SLACK,
      name: "ops",
      webhookUrl: "https://hooks.slack.com/services/T/B/x",
      eventTypePrefixes: ["alert."],
      minSeverity: Severity.ERROR,
    });
  });

  it("lists, toggles, replaces, tests and deletes by destination id", async () => {
    const client = {
      listDestinations: vi.fn().mockResolvedValue({ destinations: [{ destinationId: "d1" }] }),
      updateDestination: vi.fn().mockResolvedValue({}),
      deleteDestination: vi.fn().mockResolvedValue({}),
      testDestination: vi.fn().mockResolvedValue({ delivered: true, httpStatus: 204 }),
    };
    const api = createDestinationsApi(clientWith(client), "");

    expect(await api.list()).toEqual([{ destinationId: "d1" }]);
    const target = { destinationId: "d1", etag: "e1" };
    await api.setEnabled(target, false);
    expect(client.updateDestination).toHaveBeenCalledWith({
      projectId: "",
      destinationId: "d1",
      resource: { enabled: false, etag: "e1" },
      updateMask: { paths: ["enabled"] },
    });
    await api.replaceWebhookUrl(target, "https://hooks.slack.com/services/T/B/new");
    expect(client.updateDestination).toHaveBeenCalledWith({
      projectId: "",
      destinationId: "d1",
      resource: { webhookUrl: "https://hooks.slack.com/services/T/B/new", etag: "e1" },
      updateMask: { paths: ["webhook_url"] },
    });
    expect(await api.test("d1")).toEqual({ delivered: true, httpStatus: 204 });
    await api.remove("d1");
    expect(client.deleteDestination).toHaveBeenCalledWith({ projectId: "", destinationId: "d1" });
  });

  it("scopes every call to the project for PROJECT destinations", async () => {
    const client = {
      listDestinations: vi.fn().mockResolvedValue({ destinations: [] }),
      deleteDestination: vi.fn().mockResolvedValue({}),
    };
    const api = createDestinationsApi(clientWith(client), "proj-1");

    await api.list();
    await api.remove("d1");

    expect(client.listDestinations).toHaveBeenCalledWith({ projectId: "proj-1" });
    expect(client.deleteDestination).toHaveBeenCalledWith({ projectId: "proj-1", destinationId: "d1" });
  });
});
