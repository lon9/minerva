import { afterEach, describe, expect, test } from "vitest";
import { ProjectService } from "../gen/paas/project/v1/project_pb.js";
import { projectClient } from "./project.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

async function setup(impl: Parameters<typeof serveForTest<typeof ProjectService>>[1]) {
  const { client, close } = await serveForTest(ProjectService, impl);
  closers.push(close);
  return projectClient(client);
}

describe("projectClient", () => {
  test("listProjects follows pages with no arguments", async () => {
    // Arrange
    const p = await setup({
      listProjects: (req) =>
        req.pageToken
          ? { projects: [{ projectId: "2" }], nextPageToken: "" }
          : { projects: [{ projectId: "1" }], nextPageToken: "n" },
    });

    // Act
    const ids: string[] = [];
    for await (const x of p.listProjects()) ids.push(x.projectId);

    // Assert
    expect(ids).toEqual(["1", "2"]);
  });

  test("environments are paged and deleteEnvironment resolves to undefined", async () => {
    // Arrange
    const p = await setup({
      listEnvironments: () => ({ environments: [{ environmentId: "e" }], nextPageToken: "" }),
      deleteEnvironment: () => ({}),
    });

    // Act
    const envs: string[] = [];
    for await (const e of p.listEnvironments({ projectId: "p" })) envs.push(e.environmentId);
    const out = await p.deleteEnvironment({ projectId: "p", environmentId: "e" });

    // Assert
    expect(envs).toEqual(["e"]);
    expect(out).toBeUndefined();
  });

  test("service enablement unwraps the responses", async () => {
    // Arrange
    const p = await setup({
      enableService: () => ({ enabledService: { serviceName: "storage" } }),
      listEnabledServices: () => ({ enabledServices: [{ serviceName: "storage" }] }),
      listAvailableServices: () => ({ services: [{ serviceName: "pubsub" }] }),
    });

    // Act
    const enabled = await p.enableService({ projectId: "p", serviceName: "storage" });
    const list = await p.listEnabledServices({ projectId: "p" });
    const avail = await p.listAvailableServices({ projectId: "p" });

    // Assert
    expect(enabled?.serviceName).toBe("storage");
    expect(list).toHaveLength(1);
    expect(avail[0]?.serviceName).toBe("pubsub");
  });
});
