import { readFileSync } from "node:fs";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { SecretService } from "../gen/paas/secret/v1/secret_pb.js";
import { MAX_SECRET_CACHE_ENTRIES, secretClient } from "./secret.js";
import { serveForTest } from "./testserver.js";

interface Step {
  advanceMs: number;
  project: string;
  name: string;
  version: number;
  server: { value?: string; error?: string };
  expect: { value?: string; error?: boolean };
  calls: number;
}

const fixture = JSON.parse(readFileSync(new URL("../../../testdata/secretcache.json", import.meta.url), "utf8")) as {
  cases: { name: string; ttlMs: number; steps: Step[] }[];
};

async function fakeSecretService() {
  const state = { answer: {} as Step["server"], calls: 0, adds: 0 };
  const served = await serveForTest(SecretService, {
    accessSecretVersion: () => {
      state.calls++;
      if (state.answer.error) throw new ConnectError(state.answer.error, Code.Unavailable);
      return { data: new TextEncoder().encode(state.answer.value), version: 1 };
    },
    addSecretVersion: () => {
      state.adds++;
      throw new ConnectError("try again", Code.Unavailable);
    },
  });
  return { state, ...served };
}

const text = (b: Uint8Array) => new TextDecoder().decode(b);

describe("secret value cache", () => {
  for (const tc of fixture.cases) {
    it(tc.name, async () => {
      const { state, client, close } = await fakeSecretService();
      let now = 0;
      const secrets = secretClient(client, { cacheTtlMs: tc.ttlMs, now: () => now });
      try {
        for (const step of tc.steps) {
          now += step.advanceMs;
          state.answer = step.server;
          const read = secrets.accessSecretVersion({
            projectId: step.project,
            secretName: step.name,
            version: step.version,
          });
          if (step.expect.error) await expect(read).rejects.toThrow();
          else expect(text((await read).data)).toBe(step.expect.value);
          expect(state.calls).toBe(step.calls);
        }
      } finally {
        await close();
      }
    });
  }

  it("hands out copies the caller cannot use to change the cache", async () => {
    const { state, client, close } = await fakeSecretService();
    state.answer = { value: "abc" };
    const secrets = secretClient(client);
    try {
      const req = { projectId: "p", secretName: "a" };
      (await secrets.accessSecretVersion(req)).data[0] = 88;
      (await secrets.accessSecretVersion(req)).data[1] = 89;
      expect(text((await secrets.accessSecretVersion(req)).data)).toBe("abc");
      expect(state.calls).toBe(1);
    } finally {
      await close();
    }
  });

  it("never retries addSecretVersion", async () => {
    const { state, client, close } = await fakeSecretService();
    try {
      await expect(secretClient(client).addSecretVersion({ projectId: "p", secretId: "sec-a" })).rejects.toThrow();
      expect(state.adds).toBe(1);
    } finally {
      await close();
    }
  });
});

describe("secret value cache limit", () => {
  it("drops the value stored longest ago past the limit", async () => {
    const served = await fakeSecretService();
    served.state.answer = { value: "v" };
    const secrets = secretClient(served.client);
    for (let i = 0; i <= MAX_SECRET_CACHE_ENTRIES; i++)
      await secrets.accessSecretVersion({ projectId: "p", secretName: `s${i}` });
    served.state.calls = 0;

    await secrets.accessSecretVersion({ projectId: "p", secretName: `s${MAX_SECRET_CACHE_ENTRIES}` });
    expect(served.state.calls).toBe(0);
    await secrets.accessSecretVersion({ projectId: "p", secretName: "s0" });
    expect(served.state.calls).toBe(1);
    await served.close();
  }, 30_000);
});
