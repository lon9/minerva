import { describe, expect, test } from "vitest";
import type { Client } from "../client.js";
import { workspaceClient } from "./workspace.js";

/** Records the call options each RPC is given. */
function recording() {
  const options: unknown[] = [];
  const call = async (_req: unknown, o?: unknown) => {
    options.push(o);
    return {};
  };
  const client = {
    service: () => ({ execCommand: call, getExec: call, writeFile: call, readFile: call }),
  } as unknown as Client;
  return { options, workspaces: workspaceClient(client) };
}

describe("workspaceClient", () => {
  test("gives a call that runs in the Pod a deadline past the command limit", async () => {
    // Arrange
    const { options, workspaces } = recording();

    // Act
    await workspaces.execCommand({ timeoutSeconds: 45 });
    await workspaces.execCommand({});
    await workspaces.writeFile({});
    await workspaces.readFile({});

    // Assert
    expect(options).toEqual([60_000, 45_000, 60_000, 60_000].map((timeoutMs) => ({ timeoutMs })));
  });

  test("gives getExec a deadline past its wait", async () => {
    const { options, workspaces } = recording();

    await workspaces.getExec({ waitSeconds: 30 });
    await workspaces.getExec({});

    expect(options).toEqual([45_000, 15_000].map((timeoutMs) => ({ timeoutMs })));
  });
});
