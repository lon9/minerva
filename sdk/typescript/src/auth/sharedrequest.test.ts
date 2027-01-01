import { describe, expect, test } from "vitest";
import { ServiceAccountTokenSource } from "./clientcredentials.js";
import type { FetchFn } from "./oauth.js";

const cfg = { clientId: "id", clientSecret: "sec", tokenUrl: "https://hydra/oauth2/token" };

/** A token endpoint that answers when told to, and honours the request's signal. */
function heldFetch() {
  let release: () => void = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  const fn: FetchFn = async (_input, init) => {
    await new Promise<void>((resolve, reject) => {
      init?.signal?.addEventListener("abort", () => reject(init.signal?.reason), { once: true });
      void held.then(resolve);
    });
    return new Response(JSON.stringify({ access_token: "t", expires_in: 600 }));
  };
  return { fn, release };
}

describe("a token request shared between callers", () => {
  test("survives the first caller giving up", async () => {
    const f = heldFetch();
    const source = new ServiceAccountTokenSource(cfg, { fetch: f.fn });
    const abort = new AbortController();
    const first = source.token(abort.signal);
    const second = source.token();

    abort.abort(new Error("first caller gave up"));
    await expect(first).rejects.toThrow("first caller gave up");
    f.release();

    await expect(second).resolves.toBe("t");
  });

  test("an already aborted caller is rejected", async () => {
    const f = heldFetch();
    const source = new ServiceAccountTokenSource(cfg, { fetch: f.fn });

    await expect(source.token(AbortSignal.abort(new Error("too late")))).rejects.toThrow("too late");
    f.release();
  });
});
