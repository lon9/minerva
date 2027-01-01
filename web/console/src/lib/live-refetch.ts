import type { UseQueryResult } from "@tanstack/react-query";
import { useEffect, useRef } from "react";

// ADR-0102: a resource's Get/List is the source of truth for provisioning
// progress. Notifications are only a hint to refetch, and polling with
// backoff covers dropped notifications. This module is the single place
// that wires those triggers so screens only declare what "non-terminal"
// means for their resource.

export const INITIAL_POLL_MS = 1_000;
export const MAX_POLL_MS = 30_000;
const BACKOFF_FACTOR = 2;

export function backoffIntervalMs(attempt: number): number {
  return Math.min(INITIAL_POLL_MS * BACKOFF_FACTOR ** attempt, MAX_POLL_MS);
}

export type NotificationPayload = Record<string, unknown>;

// parseNotificationPayload returns the decoded JSON object, or an empty
// object when the payload is empty, malformed or not an object, so a bad
// payload never breaks the notification stream.
export function parseNotificationPayload(raw: string): NotificationPayload {
  if (!raw) return {};
  try {
    const parsed: unknown = JSON.parse(raw);
    if (parsed !== null && typeof parsed === "object" && !Array.isArray(parsed)) {
      return parsed as NotificationPayload;
    }
  } catch {
    // fall through
  }
  return {};
}

type Signal = { kind: "notification"; payload: NotificationPayload } | { kind: "reconnect" };
type Listener = (signal: Signal) => void;

const listeners = new Set<Listener>();

function publish(signal: Signal): void {
  for (const listener of listeners) listener(signal);
}

export function publishNotification(payload: NotificationPayload): void {
  publish({ kind: "notification", payload });
}

export function publishReconnect(): void {
  publish({ kind: "reconnect" });
}

function subscribe(listener: Listener): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

interface LiveRefetchOptions<TData> {
  // True while the resource has not reached a terminal state.
  isPending: (data: TData) => boolean;
  // Payload keys (e.g. "build_id") whose presence in a notification means
  // this resource may have changed.
  notificationKeys: readonly string[];
}

// useLiveRefetch refetches `query` on (1) a notification carrying one of
// `notificationKeys`, (2) a notification-stream reconnect, and (3) a
// backoff timer while `isPending(data)`. Mount and window focus refetches
// come from react-query itself.
export function useLiveRefetch<TData, TError>(
  query: UseQueryResult<TData, TError>,
  { isPending, notificationKeys }: LiveRefetchOptions<TData>,
): void {
  const { data, dataUpdatedAt, errorUpdatedAt, refetch } = query;
  const attemptRef = useRef(0);
  const keysRef = useRef(notificationKeys);
  keysRef.current = notificationKeys;

  useEffect(
    () =>
      subscribe((signal) => {
        if (signal.kind === "reconnect" || keysRef.current.some((key) => key in signal.payload)) {
          void refetch();
        }
      }),
    [refetch],
  );

  const pending = data !== undefined && isPending(data);
  // biome-ignore lint/correctness/useExhaustiveDependencies: dataUpdatedAt and errorUpdatedAt are re-run triggers, not read inside the effect
  useEffect(() => {
    if (!pending) {
      attemptRef.current = 0;
      return;
    }
    const timer = setTimeout(() => {
      attemptRef.current += 1;
      void refetch();
    }, backoffIntervalMs(attemptRef.current));
    return () => clearTimeout(timer);
  }, [pending, dataUpdatedAt, errorUpdatedAt, refetch]);
}
