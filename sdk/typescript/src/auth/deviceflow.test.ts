import { Code } from "@connectrpc/connect";
import { describe, expect, test } from "vitest";
import { startDeviceLogin, waitForDeviceLogin } from "./deviceflow.js";
import { fakeFetch } from "./testutil.js";

const cfg = {
  clientId: "cli",
  deviceAuthUrl: "https://h/device/auth",
  tokenUrl: "https://h/token",
  scopes: ["openid", "offline_access"],
};
const pending = { status: 400, json: { error: "authorization_pending" } };

describe("device flow", () => {
  test("startDeviceLogin parses the device authorization response", async () => {
    const f = fakeFetch([
      { json: { device_code: "d", user_code: "U-1", verification_uri: "https://v", expires_in: 600, interval: 2 } },
    ]);
    const a = await startDeviceLogin(cfg, { fetch: f.fn, now: () => 0 });
    expect(a).toMatchObject({
      deviceCode: "d",
      userCode: "U-1",
      verificationUri: "https://v",
      expiresAtMs: 600_000,
      intervalMs: 2000,
    });
    expect(new URLSearchParams(f.calls[0].body).get("scope")).toBe("openid offline_access");
  });

  test("waitForDeviceLogin keeps polling through pending and slow_down", async () => {
    const f = fakeFetch([
      pending,
      { status: 400, json: { error: "slow_down" } },
      { json: { access_token: "t", refresh_token: "r", expires_in: 60 } },
    ]);
    const sleeps: number[] = [];
    const tok = await waitForDeviceLogin(
      cfg,
      { deviceCode: "d", userCode: "u", verificationUri: "v", expiresAtMs: 1e15, intervalMs: 1000 },
      { fetch: f.fn, now: () => 0, sleep: async (ms) => void sleeps.push(ms) },
    );
    expect(tok.accessToken).toBe("t");
    expect(tok.refreshToken).toBe("r");
    expect(sleeps).toEqual([1000, 1000, 6000]);
    expect(new URLSearchParams(f.calls[0].body).get("grant_type")).toBe("urn:ietf:params:oauth:grant-type:device_code");
  });

  test("access_denied stops with unauthenticated", async () => {
    const f = fakeFetch([{ status: 400, json: { error: "access_denied" } }]);
    const err = await waitForDeviceLogin(
      cfg,
      { deviceCode: "d", userCode: "u", verificationUri: "v", expiresAtMs: 1e15, intervalMs: 1 },
      { fetch: f.fn, sleep: async () => {} },
    ).catch((e) => e);
    expect(err.code).toBe(Code.Unauthenticated);
  });

  test("an expired device code ends the wait", async () => {
    const f = fakeFetch([pending]);
    const err = await waitForDeviceLogin(
      cfg,
      { deviceCode: "d", userCode: "u", verificationUri: "v", expiresAtMs: 5, intervalMs: 1 },
      { fetch: f.fn, now: () => 10, sleep: async () => {} },
    ).catch((e) => e);
    expect(err.code).toBe(Code.DeadlineExceeded);
  });

  test("a malformed device response is unavailable", async () => {
    const f = fakeFetch([{ json: { user_code: "x" } }]);
    await expect(startDeviceLogin(cfg, { fetch: f.fn })).rejects.toMatchObject({ code: Code.Unavailable });
  });
});
