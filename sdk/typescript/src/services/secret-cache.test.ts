import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ExpiringCache } from "./secret-cache.js";

describe("ExpiringCache", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("drops an expired value without another store", () => {
    const cache = new ExpiringCache<string>(1000, Date.now);
    cache.set("a", "v", Date.now() + 60_000);

    vi.advanceTimersByTime(60_000);

    expect(cache.size).toBe(0);
  });

  it("keeps a later value and drops it at its own expiry", () => {
    const cache = new ExpiringCache<string>(1000, Date.now);
    cache.set("a", "v", Date.now() + 10);
    cache.set("b", "v", Date.now() + 50);

    vi.advanceTimersByTime(10);
    expect(cache.size).toBe(1);
    vi.advanceTimersByTime(40);
    expect(cache.size).toBe(0);
  });

  it("does not spin on a lifetime longer than a timer can wait", () => {
    const cache = new ExpiringCache<string>(1000, Date.now);
    cache.set("a", "v", Date.now() + 2 ** 40);

    vi.advanceTimersByTime(1000);

    expect(cache.size).toBe(1);
    expect(vi.getTimerCount()).toBe(1);
  });
});
