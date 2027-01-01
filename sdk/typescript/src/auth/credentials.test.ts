import { chmod, mkdtemp, readFile, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Code } from "@connectrpc/connect";
import { beforeEach, describe, expect, test } from "vitest";
import { defaultCredentialsPath, Store } from "./credentials.js";

let path: string;
beforeEach(async () => {
  path = join(await mkdtemp(join(tmpdir(), "creds-")), "sub", "credentials.json");
});

describe("Store", () => {
  test("saves with 0600/0700, keeps other profiles, and round-trips", async () => {
    const s = new Store(path);
    await s.save("a", { refreshToken: "r", accessToken: "x", expiry: "2026-12-06T12:00:00Z" });
    await s.save("b", { serviceAccountClientId: "id", serviceAccountClientSecret: "sec" });
    expect((await stat(path)).mode & 0o777).toBe(0o600);
    expect((await stat(join(path, ".."))).mode & 0o777).toBe(0o700);
    expect(await s.load("a")).toMatchObject({ refreshToken: "r", accessToken: "x", expiry: "2026-12-06T12:00:00Z" });
    expect(await s.load("b")).toMatchObject({ serviceAccountClientId: "id", serviceAccountClientSecret: "sec" });
  });

  test("writes the Go-compatible wire format", async () => {
    await new Store(path).save("default", { refreshToken: "r" });
    const wire = JSON.parse(await readFile(path, "utf8"));
    expect(wire).toEqual({ default: { refresh_token: "r", expiry: "0001-01-01T00:00:00Z" } });
  });

  test("a zero expiry from Go reads as unknown", async () => {
    const s = new Store(path);
    await s.save("p", { refreshToken: "r" });
    expect((await s.load("p")).expiry).toBeUndefined();
  });

  test("rejects a file readable by group or others", async () => {
    const s = new Store(path);
    await s.save("p", { refreshToken: "r" });
    await chmod(path, 0o644);
    await expect(s.load("p")).rejects.toMatchObject({
      code: Code.Unauthenticated,
      rawMessage: expect.stringContaining("chmod 600"),
    });
  });

  test("missing file and missing profile are errors", async () => {
    const s = new Store(path);
    await expect(s.load("p")).rejects.toThrow();
    await s.save("q", { refreshToken: "r" });
    await expect(s.load("p")).rejects.toThrow(/no saved credentials for profile "p"/);
  });

  test("rejects malformed JSON and a prototype-named profile", async () => {
    const s = new Store(path);
    await s.save("q", { refreshToken: "r" });
    await expect(s.load("__proto__")).rejects.toThrow(/no saved credentials/);
    await writeFile(path, "{nope", { mode: 0o600 });
    await expect(s.load("q")).rejects.toThrow(/parse credentials file/);
  });

  test("delete removes only one profile", async () => {
    const s = new Store(path);
    await s.save("a", { refreshToken: "1" });
    await s.save("b", { refreshToken: "2" });
    await s.delete("a");
    await expect(s.load("a")).rejects.toThrow();
    expect((await s.load("b")).refreshToken).toBe("2");
  });

  test("default path honours XDG_CONFIG_HOME", () => {
    expect(defaultCredentialsPath({ XDG_CONFIG_HOME: "/x" })).toBe("/x/minerva/credentials.json");
  });
});
