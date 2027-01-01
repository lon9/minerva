import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import React from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  backoffIntervalMs,
  INITIAL_POLL_MS,
  MAX_POLL_MS,
  parseNotificationPayload,
  publishNotification,
  publishReconnect,
  useLiveRefetch,
} from "./live-refetch";

function wrapperFor(client: QueryClient) {
  return ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
}

describe("backoffIntervalMs", () => {
  it("starts at the initial interval and doubles up to the cap", () => {
    expect(backoffIntervalMs(0)).toBe(INITIAL_POLL_MS);
    expect(backoffIntervalMs(1)).toBe(INITIAL_POLL_MS * 2);
    expect(backoffIntervalMs(2)).toBe(INITIAL_POLL_MS * 4);
    expect(backoffIntervalMs(50)).toBe(MAX_POLL_MS);
  });
});

describe("parseNotificationPayload", () => {
  it("returns the JSON object for a valid payload", () => {
    expect(parseNotificationPayload('{"build_id":"b1"}')).toEqual({ build_id: "b1" });
  });

  it("returns an empty object for empty or malformed payloads", () => {
    expect(parseNotificationPayload("")).toEqual({});
    expect(parseNotificationPayload("not json")).toEqual({});
    expect(parseNotificationPayload("[1,2]")).toEqual({});
  });
});

describe("useLiveRefetch", () => {
  beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true }));
  afterEach(() => vi.useRealTimers());

  function setup(opts: { pending: boolean }) {
    const queryFn = vi.fn().mockResolvedValue({ pending: opts.pending });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const hook = renderHook(
      () => {
        const query = useQuery({ queryKey: ["x"], queryFn });
        useLiveRefetch(query, {
          isPending: (data) => data.pending,
          notificationKeys: ["build_id"],
        });
        return query;
      },
      { wrapper: wrapperFor(client) },
    );
    return { queryFn, hook };
  }

  it("polls with backoff while the resource is non-terminal", async () => {
    const { queryFn } = setup({ pending: true });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    expect(queryFn).toHaveBeenCalledTimes(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(INITIAL_POLL_MS);
    });
    expect(queryFn).toHaveBeenCalledTimes(2);

    // The second interval is doubled, so one initial interval is not enough.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(INITIAL_POLL_MS);
    });
    expect(queryFn).toHaveBeenCalledTimes(2);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(INITIAL_POLL_MS);
    });
    expect(queryFn).toHaveBeenCalledTimes(3);
  });

  it("stops polling once the resource is terminal", async () => {
    const { queryFn } = setup({ pending: false });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(MAX_POLL_MS * 2);
    });
    expect(queryFn).toHaveBeenCalledTimes(1);
  });

  it("refetches when a notification carrying a watched id arrives", async () => {
    const { queryFn } = setup({ pending: false });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });

    await act(async () => {
      publishNotification({ build_id: "b1" });
    });
    expect(queryFn).toHaveBeenCalledTimes(2);
  });

  it("ignores notifications without a watched id", async () => {
    const { queryFn } = setup({ pending: false });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });

    await act(async () => {
      publishNotification({ release_id: "r1" });
    });
    expect(queryFn).toHaveBeenCalledTimes(1);
  });

  it("refetches when the notification stream reconnects", async () => {
    const { queryFn } = setup({ pending: false });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });

    await act(async () => {
      publishReconnect();
    });
    expect(queryFn).toHaveBeenCalledTimes(2);
  });
});
