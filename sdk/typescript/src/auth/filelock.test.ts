import { chmod, mkdtemp, readdir, readFile, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Code } from "@connectrpc/connect";
import { beforeEach, describe, expect, test, vi } from "vitest";
import { Store } from "./credentials.js";
import { LOCK_SUFFIX, retryWhileOpen, withFileLock } from "./filelock.js";
import { fakeFetch } from "./testutil.js";

let dir: string;
let path: string;
beforeEach(async () => {
  dir = await mkdtemp(join(tmpdir(), "lock-"));
  path = join(dir, "credentials.json");
});

describe("withFileLock", () => {
  test("a lock whose owner died is taken over, but not before it is stale", async () => {
    await writeFile(path + LOCK_SUFFIX, "dead");
    const start = performance.now();

    await withFileLock(path + LOCK_SUFFIX, async () => {}, { staleMs: 200 });

    expect(performance.now() - start).toBeGreaterThanOrEqual(200);
    expect(await readdir(dir)).toEqual([]);
  });

  test("a live owner is waited for however long it takes", async () => {
    await withFileLock(
      path + LOCK_SUFFIX,
      async () => {
        const waiter = withFileLock(path + LOCK_SUFFIX, async () => {}, { staleMs: 200, waitTimeoutMs: 1000 });
        await expect(waiter).rejects.toMatchObject({ code: Code.Unavailable });
      },
      { staleMs: 200 },
    );
  });

  test("releasing leaves a lock that someone else took", async () => {
    await withFileLock(path + LOCK_SUFFIX, () => writeFile(path + LOCK_SUFFIX, "someone else"));

    expect(await readFile(path + LOCK_SUFFIX, "utf8")).toBe("someone else");
  });

  test("a failure inside releases the lock", async () => {
    await expect(withFileLock(path + LOCK_SUFFIX, () => Promise.reject(new Error("x")))).rejects.toThrow("x");

    expect(await readdir(dir)).toEqual([]);
  });
});

describe("retryWhileOpen", () => {
  const failing = (times: number, code: string) => {
    const fn = vi.fn(async () => {
      if (fn.mock.calls.length <= times) throw Object.assign(new Error(code), { code });
      return "done";
    });
    return fn;
  };

  test("retries on Windows until the other process has closed the file", async () => {
    expect(await retryWhileOpen(failing(3, "EPERM"), "win32")).toBe("done");
  });

  test("fails at once elsewhere, and for a file that is gone", async () => {
    const other = failing(1, "EPERM");
    await expect(retryWhileOpen(other, "linux")).rejects.toThrow("EPERM");
    const gone = failing(1, "ENOENT");
    await expect(retryWhileOpen(gone, "win32")).rejects.toThrow("ENOENT");
    expect([other.mock.calls.length, gone.mock.calls.length]).toEqual([1, 1]);
  });
});

test("an unwritable store is reported before the refresh token is spent", async () => {
  await new Store(path).save("p", { refreshToken: "r" });
  await chmod(dir, 0o555);
  const f = fakeFetch([]);
  const { Resolver } = await import("./resolver.js");
  try {
    const r = new Resolver({ store: new Store(path), profile: "p", tokenUrl: "https://h/token", env: {}, fetch: f.fn });
    await expect(r.token()).rejects.toMatchObject({ code: Code.Unauthenticated });
  } finally {
    await chmod(dir, 0o755);
  }
  expect(f.calls).toEqual([]);
});

test("concurrent writers keep each other's profiles", async () => {
  await Promise.all([...Array(10).keys()].map((i) => new Store(path).save(`p${i}`, { refreshToken: "r" })));

  expect(Object.keys(JSON.parse(await readFile(path, "utf8")))).toHaveLength(10);
  expect(await readdir(dir)).toEqual(["credentials.json"]);
});

// A fresh copy of the modules shares no memory with the others, like another process.
test("resolvers that share only the file refresh once", async () => {
  await new Store(path).save("p", { refreshToken: "refresh-0" });
  let current = "refresh-0";
  let refreshes = 0;
  const endpoint = (async (_url: string, init: RequestInit) => {
    const presented = new URLSearchParams(init.body as string).get("refresh_token");
    await new Promise((r) => setTimeout(r, 50));
    if (presented !== current) return new Response('{"error":"invalid_grant"}', { status: 400 });
    current = `refresh-${++refreshes}`;
    return Response.json({ access_token: `access-${refreshes}`, refresh_token: current, expires_in: 600 });
  }) as unknown as typeof fetch;
  const resolvers = [];
  for (let i = 0; i < 6; i++) {
    vi.resetModules();
    const { Resolver } = await import("./resolver.js");
    const { Store: OwnStore } = await import("./credentials.js");
    resolvers.push(
      new Resolver({ store: new OwnStore(path), profile: "p", tokenUrl: "https://h/token", env: {}, fetch: endpoint }),
    );
  }

  const tokens = await Promise.all(resolvers.map((r) => r.token()));

  expect(tokens).toEqual(Array(6).fill("access-1"));
  expect(refreshes).toBe(1);
});
