import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it, vi } from "vitest";
import { retryOnUnavailable } from "./retry-on-unavailable";

const unavailable = () => new ConnectError("namespace not ready", Code.Unavailable);

describe("retryOnUnavailable", () => {
  it("returns the first successful result without retrying", async () => {
    const fn = vi.fn().mockResolvedValue("ok");

    const result = await retryOnUnavailable(fn, { attempts: 3, delayMs: 0 });

    expect(result).toBe("ok");
    expect(fn).toHaveBeenCalledTimes(1);
  });

  it("retries on Unavailable until the call succeeds", async () => {
    const fn = vi
      .fn()
      .mockRejectedValueOnce(unavailable())
      .mockRejectedValueOnce(unavailable())
      .mockResolvedValue("ok");

    const result = await retryOnUnavailable(fn, { attempts: 5, delayMs: 0 });

    expect(result).toBe("ok");
    expect(fn).toHaveBeenCalledTimes(3);
  });

  it("throws the last Unavailable error after exhausting attempts", async () => {
    const fn = vi.fn().mockRejectedValue(unavailable());

    await expect(retryOnUnavailable(fn, { attempts: 3, delayMs: 0 })).rejects.toMatchObject({ code: Code.Unavailable });
    expect(fn).toHaveBeenCalledTimes(3);
  });

  it("does not retry other errors", async () => {
    const fn = vi.fn().mockRejectedValue(new ConnectError("slug taken", Code.AlreadyExists));

    await expect(retryOnUnavailable(fn, { attempts: 5, delayMs: 0 })).rejects.toMatchObject({
      code: Code.AlreadyExists,
    });
    expect(fn).toHaveBeenCalledTimes(1);
  });

  it("does not retry non-Connect errors", async () => {
    const fn = vi.fn().mockRejectedValue(new Error("boom"));

    await expect(retryOnUnavailable(fn, { attempts: 5, delayMs: 0 })).rejects.toThrow("boom");
    expect(fn).toHaveBeenCalledTimes(1);
  });
});
