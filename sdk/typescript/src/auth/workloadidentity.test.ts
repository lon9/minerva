import { mkdtemp, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Code } from "@connectrpc/connect";
import { beforeEach, describe, expect, test } from "vitest";
import { fakeFetch } from "./testutil.js";
import { isProjectedTokenNotRotated, WorkloadIdentity } from "./workloadidentity.js";

let file: string;
beforeEach(async () => {
  file = join(await mkdtemp(join(tmpdir(), "wi-")), "token");
  await writeFile(file, " proj-1\n");
});
const ok = (n: string, secs = 300) => ({ json: { accessToken: n, expiresInSeconds: secs } });

describe("WorkloadIdentity", () => {
  test("exchanges the trimmed projected token via Connect JSON and caches it", async () => {
    const f = fakeFetch([ok("a")]);
    const wi = new WorkloadIdentity("https://gw/", file, { fetch: f.fn, now: () => 0 });
    expect(await wi.token()).toBe("a");
    expect(await wi.token()).toBe("a");
    expect(f.calls).toHaveLength(1);
    expect(f.calls[0].url).toBe("https://gw/paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken");
    expect(JSON.parse(f.calls[0].body)).toEqual({ projectedToken: "proj-1" });
  });

  test("serializes concurrent calls into one exchange", async () => {
    const f = fakeFetch([ok("a")]);
    const wi = new WorkloadIdentity("https://gw", file, { fetch: f.fn });
    expect(await Promise.all([wi.token(), wi.token(), wi.token()])).toEqual(["a", "a", "a"]);
    expect(f.calls).toHaveLength(1);
  });

  test("near expiry with the same projected token returns the cache, or fails once expired", async () => {
    let t = 0;
    const f = fakeFetch([ok("a", 100)]);
    const wi = new WorkloadIdentity("https://gw", file, { fetch: f.fn, now: () => t });
    await wi.token();
    t = 50_000; // inside the 60s margin, still valid
    expect(await wi.token()).toBe("a");
    t = 101_000;
    expect(isProjectedTokenNotRotated(await wi.token().catch((e) => e))).toBe(true);
    expect(f.calls).toHaveLength(1);
  });

  test("re-reads a rotated projected token and exchanges again", async () => {
    let t = 0;
    const f = fakeFetch([ok("a", 100), ok("b", 100)]);
    const wi = new WorkloadIdentity("https://gw", file, { fetch: f.fn, now: () => t });
    await wi.token();
    await writeFile(file, "proj-2");
    t = 50_000;
    expect(await wi.token()).toBe("b");
    expect(JSON.parse(f.calls[1].body).projectedToken).toBe("proj-2");
  });

  test("a failed refresh serves the still-valid cache and backs off 10s", async () => {
    let t = 0;
    const f = fakeFetch([ok("a", 100), { status: 503, json: { code: "unavailable", message: "x" } }]);
    const wi = new WorkloadIdentity("https://gw", file, { fetch: f.fn, now: () => t });
    await wi.token();
    await writeFile(file, "proj-2");
    t = 50_000;
    expect(await wi.token()).toBe("a");
    t = 55_000;
    expect(await wi.token()).toBe("a");
    expect(f.calls).toHaveLength(2); // no retry inside 10s
    t = 61_000;
    await wi.token();
    expect(f.calls).toHaveLength(3);
  });

  test("an exchange failure with no cache surfaces code: message (http N)", async () => {
    const f = fakeFetch([{ status: 503, json: { code: "unavailable", message: "jti used" } }]);
    const err = await new WorkloadIdentity("https://gw", file, { fetch: f.fn }).token().catch((e) => e);
    expect(err.code).toBe(Code.Unavailable);
    expect(err.rawMessage).toContain("unavailable: jti used (http 503)");
  });

  test("a non-Connect error body falls back to the http status", async () => {
    const f = fakeFetch([{ status: 502, text: "<html>bad gateway</html>" }]);
    const err = await new WorkloadIdentity("https://gw", file, { fetch: f.fn }).token().catch((e) => e);
    expect(err.rawMessage).toContain(": http 502");
  });

  test.each([{ json: { accessToken: "", expiresInSeconds: 5 } }, { json: { accessToken: "x" } }, { text: "nope" }])(
    "malformed response %#",
    async (resp) => {
      const f = fakeFetch([resp]);
      await expect(new WorkloadIdentity("https://gw", file, { fetch: f.fn }).token()).rejects.toThrow(
        /malformed response/,
      );
    },
  );

  test("a missing token file is an error", async () => {
    await expect(new WorkloadIdentity("https://gw", `${file}.missing`).token()).rejects.toThrow(/read projected token/);
  });
});
