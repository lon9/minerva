import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, test } from "vitest";
import { DEFAULT_POLL_INTERVAL_MS, pollUntil } from "./poll.js";

describe("pollUntil", () => {
  test("returns the first value that satisfies done", async () => {
    // Arrange
    let n = 0;
    const get = async () => ++n;

    // Act
    const v = await pollUntil(get, (x) => x === 3, { intervalMs: 1 });

    // Assert
    expect(v).toBe(3);
    expect(n).toBe(3);
  });

  test("rejects with the get error without polling again", async () => {
    // Arrange
    let n = 0;
    const get = async () => {
      n++;
      throw new Error("get failed");
    };

    // Act / Assert
    await expect(pollUntil(get, () => false, { intervalMs: 1 })).rejects.toThrow("get failed");
    expect(n).toBe(1);
  });

  test("rejects with the abort reason when the signal aborts while waiting", async () => {
    // Arrange
    const ac = new AbortController();
    const get = async () => {
      setTimeout(() => ac.abort(new Error("stop")), 5);
      return 0;
    };

    // Act / Assert
    await expect(pollUntil(get, () => false, { intervalMs: 10_000, signal: ac.signal })).rejects.toThrow("stop");
  });

  test("rejects with the abort reason when the signal aborts while reads keep failing", async () => {
    // Arrange
    const ac = new AbortController();
    let n = 0;
    const get = async () => {
      if (++n === 3) ac.abort(new Error("stop"));
      throw new ConnectError("backend down", Code.Unavailable);
    };

    // Act / Assert
    await expect(pollUntil(get, () => false, { intervalMs: 1, signal: ac.signal })).rejects.toThrow("stop");
    expect(n).toBe(3);
  });

  test("passes the signal to get so an in-flight call can be cancelled", async () => {
    // Arrange
    const ac = new AbortController();
    let received: AbortSignal | undefined;
    const get = async (signal?: AbortSignal) => {
      received = signal;
      return 1;
    };

    // Act
    await pollUntil(get, () => true, { signal: ac.signal });

    // Assert
    expect(received).toBe(ac.signal);
  });

  test("defaults the interval to 2 seconds", () => {
    expect(DEFAULT_POLL_INTERVAL_MS).toBe(2000);
  });
});
