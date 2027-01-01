import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, test } from "vitest";
import { getServiceAccountToken, ServiceAccountTokenSource } from "./clientcredentials.js";
import { fakeFetch } from "./testutil.js";

const cfg = { clientId: "id", clientSecret: "sec", tokenUrl: "https://hydra/oauth2/token" };

describe("getServiceAccountToken", () => {
  test("sends client_credentials with the gateway audience by default", async () => {
    const f = fakeFetch([{ json: { access_token: "t", expires_in: 60 } }]);
    const tok = await getServiceAccountToken(cfg, { fetch: f.fn, now: () => 1000 });
    const form = new URLSearchParams(f.calls[0].body);
    expect(form.get("grant_type")).toBe("client_credentials");
    expect(form.get("audience")).toBe("minerva-gateway");
    expect(form.has("scope")).toBe(false);
    expect(tok).toEqual({ accessToken: "t", refreshToken: undefined, expiresAtMs: 61_000 });
  });

  test("uses a custom audience and scopes", async () => {
    const f = fakeFetch([{ json: { access_token: "t" } }]);
    await getServiceAccountToken({ ...cfg, audience: "a", scopes: ["x", "y"] }, { fetch: f.fn });
    const form = new URLSearchParams(f.calls[0].body);
    expect(form.get("audience")).toBe("a");
    expect(form.get("scope")).toBe("x y");
  });

  test.each([
    [500, Code.Unavailable],
    [429, Code.Unavailable],
    [401, Code.Unauthenticated],
    [400, Code.Unauthenticated],
  ])("maps http %i to code %i", async (status, code) => {
    const f = fakeFetch([{ status, json: { error: "invalid_client" } }]);
    const err = await getServiceAccountToken(cfg, { fetch: f.fn }).catch((e) => e);
    expect(err).toBeInstanceOf(ConnectError);
    expect(err.code).toBe(code);
  });

  test("network errors are unavailable", async () => {
    const f = fakeFetch([new TypeError("fetch failed")]);
    const err = await getServiceAccountToken(cfg, { fetch: f.fn }).catch((e) => e);
    expect(err.code).toBe(Code.Unavailable);
  });

  test("a response without access_token is unauthenticated", async () => {
    const f = fakeFetch([{ json: {} }]);
    const err = await getServiceAccountToken(cfg, { fetch: f.fn }).catch((e) => e);
    expect(err.code).toBe(Code.Unauthenticated);
  });
});

describe("ServiceAccountTokenSource", () => {
  test("caches until shortly before expiry and shares concurrent requests", async () => {
    let t = 0;
    const f = fakeFetch([
      { json: { access_token: "a", expires_in: 100 } },
      { json: { access_token: "b", expires_in: 100 } },
    ]);
    const src = new ServiceAccountTokenSource(cfg, { fetch: f.fn, now: () => t });
    const [x, y] = await Promise.all([src.token(), src.token()]);
    expect([x, y]).toEqual(["a", "a"]);
    expect(f.calls).toHaveLength(1);
    t = 89_000;
    expect(await src.token()).toBe("a");
    t = 91_000; // within the 10s expiry delta
    expect(await src.token()).toBe("b");
    expect(f.calls).toHaveLength(2);
  });
});
