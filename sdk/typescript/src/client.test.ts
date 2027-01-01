import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { Code, ConnectError, type ConnectRouter } from "@connectrpc/connect";
import { connectNodeAdapter } from "@connectrpc/connect-node";
import { afterEach, describe, expect, test } from "vitest";
import { createClient } from "./client.js";
import { ProjectService } from "./gen/paas/project/v1/project_pb.js";

let server: Server | undefined;
afterEach(() => new Promise<void>((r) => (server ? server.close(() => r()) : r())));

async function serve(onCall: (authorization: string | null) => void, opts: { delayMs?: number } = {}) {
  const routes = (router: ConnectRouter) =>
    router.service(ProjectService, {
      async listProjects(_req, ctx) {
        onCall(ctx.requestHeader.get("authorization"));
        if (opts.delayMs) await new Promise((r) => setTimeout(r, opts.delayMs));
        return { projects: [], nextPageToken: "" };
      },
    });
  server = createServer(connectNodeAdapter({ routes }));
  await new Promise<void>((r) => server!.listen(0, "127.0.0.1", r));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

describe("createClient", () => {
  test("sends the static token as a bearer header", async () => {
    // Arrange
    let got: string | null = null;
    const endpoint = await serve((a) => (got = a));
    const client = createClient({ endpoint, token: "tok-1" });

    // Act
    await client.service(ProjectService).listProjects({});

    // Assert
    expect(got).toBe("Bearer tok-1");
  });

  test("resolves the token source on every call and prefers it over the static token", async () => {
    // Arrange
    const seen: (string | null)[] = [];
    const endpoint = await serve((a) => seen.push(a));
    let n = 0;
    const client = createClient({ endpoint, token: "static", tokenSource: { token: async () => `dyn-${++n}` } });
    const svc = client.service(ProjectService);

    // Act
    await svc.listProjects({});
    await svc.listProjects({});

    // Assert
    expect(seen).toEqual(["Bearer dyn-1", "Bearer dyn-2"]);
  });

  test("sends no authorization header when no credentials are given", async () => {
    // Arrange
    let got: string | null = "unset";
    const endpoint = await serve((a) => (got = a));

    // Act
    await createClient({ endpoint }).service(ProjectService).listProjects({});

    // Assert
    expect(got).toBeNull();
  });

  test("maps a token resolution failure to unauthenticated", async () => {
    // Arrange
    const endpoint = await serve(() => {});
    const client = createClient({
      endpoint,
      tokenSource: {
        token: async () => {
          throw new Error("no credentials");
        },
      },
    });

    // Act
    const err = await client
      .service(ProjectService)
      .listProjects({})
      .catch((e) => e);

    // Assert
    expect(ConnectError.from(err).code).toBe(Code.Unauthenticated);
    expect(ConnectError.from(err).rawMessage).toContain("resolve credentials");
  });

  test("keeps the code of a token failure that is an unavailable ConnectError", async () => {
    // Arrange
    const endpoint = await serve(() => {});
    const client = createClient({
      endpoint,
      tokenSource: { token: async () => Promise.reject(new ConnectError("down", Code.Unavailable)) },
    });

    // Act
    const err = await client
      .service(ProjectService)
      .listProjects({})
      .catch((e) => e);

    // Assert
    expect(ConnectError.from(err).code).toBe(Code.Unavailable);
  });

  test("times out a unary call without a deadline after callTimeoutMs", async () => {
    // Arrange
    const endpoint = await serve(() => {}, { delayMs: 500 });
    const client = createClient({ endpoint, callTimeoutMs: 50 });

    // Act
    const err = await client
      .service(ProjectService)
      .listProjects({})
      .catch((e) => e);

    // Assert
    expect(ConnectError.from(err).code).toBe(Code.DeadlineExceeded);
  });

  test("leaves a longer deadline the caller set for one call", async () => {
    // Arrange
    const endpoint = await serve(() => {}, { delayMs: 100 });
    const client = createClient({ endpoint, callTimeoutMs: 20 });

    // Act
    const res = await client.service(ProjectService).listProjects({}, { timeoutMs: 5000 });

    // Assert
    expect(res.projects).toEqual([]);
  });

  test("requires an endpoint", () => {
    expect(() => createClient({ endpoint: "" })).toThrow(/endpoint/);
  });
});
