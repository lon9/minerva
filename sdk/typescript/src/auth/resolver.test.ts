import { mkdtemp, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Code } from "@connectrpc/connect";
import { beforeEach, describe, expect, test } from "vitest";
import { Store } from "./credentials.js";
import { Resolver } from "./resolver.js";
import { fakeFetch } from "./testutil.js";

let dir: string;
let store: Store;
beforeEach(async () => {
  dir = await mkdtemp(join(tmpdir(), "res-"));
  store = new Store(join(dir, "credentials.json"));
});
const tokenUrl = "https://h/token";
const sa = (n: string) => ({ json: { access_token: n, expires_in: 3600 } });
const noEnv = {};
const absent = join(tmpdir(), "definitely-not-here");

describe("Resolver priority", () => {
  test("explicit ServiceAccount wins over env and saved credentials", async () => {
    await store.save("p", { serviceAccountClientId: "saved", serviceAccountClientSecret: "s" });
    const f = fakeFetch([sa("explicit")]);
    const r = new Resolver({
      serviceAccount: { clientId: "x", clientSecret: "y", tokenUrl },
      env: { MINERVA_SERVICE_ACCOUNT_CLIENT_ID: "e", MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET: "e" },
      store,
      profile: "p",
      fetch: f.fn,
    });
    expect(await r.token()).toBe("explicit");
    expect(new URLSearchParams(f.calls[0].body).get("client_id")).toBe("x");
  });

  test("env vars apply only when both are set, and reuse the token URL", async () => {
    const f = fakeFetch([sa("env")]);
    const env = { MINERVA_SERVICE_ACCOUNT_CLIENT_ID: "e", MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET: "s" };
    expect(await new Resolver({ env, tokenUrl, fetch: f.fn, workloadIdentityTokenPath: absent }).token()).toBe("env");
    expect(f.calls[0].url).toBe(tokenUrl);
    const half = new Resolver({ env: { MINERVA_SERVICE_ACCOUNT_CLIENT_ID: "e" }, workloadIdentityTokenPath: absent });
    await expect(half.token()).rejects.toMatchObject({ code: Code.Unauthenticated });
  });

  test("Workload Identity is used when the token file exists, before saved credentials", async () => {
    const tokenFile = join(dir, "wi-token");
    await writeFile(tokenFile, "proj");
    await store.save("p", { serviceAccountClientId: "saved", serviceAccountClientSecret: "s" });
    const f = fakeFetch([{ json: { accessToken: "wi", expiresInSeconds: 300 } }]);
    const r = new Resolver({
      env: noEnv,
      gatewayUrl: "https://gw",
      workloadIdentityTokenPath: tokenFile,
      store,
      profile: "p",
      fetch: f.fn,
    });
    expect(await r.token()).toBe("wi");
    expect(f.calls[0].url).toContain("ExchangeWorkloadIdentityToken");
  });

  test("without the token file, a saved ServiceAccount is used", async () => {
    await store.save("p", { serviceAccountClientId: "saved", serviceAccountClientSecret: "s" });
    const f = fakeFetch([sa("saved-sa")]);
    const r = new Resolver({
      env: noEnv,
      gatewayUrl: "https://gw",
      workloadIdentityTokenPath: absent,
      store,
      profile: "p",
      tokenUrl,
      fetch: f.fn,
    });
    expect(await r.token()).toBe("saved-sa");
  });

  test("no credentials at all is unauthenticated", async () => {
    const err = await new Resolver({ env: noEnv, workloadIdentityTokenPath: absent }).token().catch((e) => e);
    expect(err.code).toBe(Code.Unauthenticated);
    expect(err.rawMessage).toContain("no credentials configured");
  });

  test("a missing saved profile is unauthenticated", async () => {
    const err = await new Resolver({ env: noEnv, workloadIdentityTokenPath: absent, store, profile: "nope" })
      .token()
      .catch((e) => e);
    expect(err.code).toBe(Code.Unauthenticated);
    expect(err.rawMessage).toContain('no saved credentials for profile "nope"');
  });
});

describe("Resolver User refresh", () => {
  const base = { env: noEnv, workloadIdentityTokenPath: absent, profile: "p", tokenUrl, deviceFlowClientId: "cli" };

  test("a valid access token is returned without a request", async () => {
    await store.save("p", { refreshToken: "r", accessToken: "live", expiry: new Date(2_000_000).toISOString() });
    const f = fakeFetch([sa("x")]);
    expect(await new Resolver({ ...base, store, fetch: f.fn, now: () => 1_000_000 }).token()).toBe("live");
    expect(f.calls).toHaveLength(0);
  });

  test("an expired token is refreshed once for concurrent callers and written back", async () => {
    await store.save("p", { refreshToken: "r1", accessToken: "old", expiry: new Date(0).toISOString() });
    const f = fakeFetch([{ json: { access_token: "new", refresh_token: "r2", expires_in: 3600 } }]);
    const r = new Resolver({ ...base, store, fetch: f.fn, now: () => 1_000_000 });
    const out = await Promise.all([
      r.token(),
      r.token(),
      new Resolver({ ...base, store, fetch: f.fn, now: () => 1_000_000 }).token(),
    ]);
    expect(out).toEqual(["new", "new", "new"]);
    expect(f.calls).toHaveLength(1);
    const form = new URLSearchParams(f.calls[0].body);
    expect(form.get("grant_type")).toBe("refresh_token");
    expect(form.get("refresh_token")).toBe("r1");
    expect(form.get("client_id")).toBe("cli");
    expect(await store.load("p")).toMatchObject({ refreshToken: "r2", accessToken: "new" });
  });

  test("keeps the saved refresh_token when the response omits it", async () => {
    await store.save("p", { refreshToken: "keep", expiry: new Date(0).toISOString() });
    const f = fakeFetch([sa("new")]);
    await new Resolver({ ...base, store, fetch: f.fn, now: () => 1_000_000 }).token();
    expect((await store.load("p")).refreshToken).toBe("keep");
  });

  test("a rejected refresh is unauthenticated, an outage is unavailable", async () => {
    await store.save("p", { refreshToken: "r", expiry: new Date(0).toISOString() });
    const rejected = fakeFetch([{ status: 400, json: { error: "invalid_grant" } }]);
    expect((await new Resolver({ ...base, store, fetch: rejected.fn }).token().catch((e) => e)).code).toBe(
      Code.Unauthenticated,
    );
    const down = fakeFetch([{ status: 503 }]);
    expect((await new Resolver({ ...base, store, fetch: down.fn }).token().catch((e) => e)).code).toBe(
      Code.Unavailable,
    );
  });
});
