import type { ApiClients, Notification } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useCallback, useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import {
  backoffIntervalMs,
  parseNotificationPayload,
  publishNotification,
  publishReconnect,
} from "../../lib/live-refetch";
import { notificationTarget } from "./notification-target";

interface NotificationBellProps {
  apiClients: ApiClients;
}

const UNREAD_COUNT_QUERY_KEY = ["notification-unread-count"];
const LIST_QUERY_KEY = ["notifications-list"];

function sleep(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, ms);
    signal.addEventListener(
      "abort",
      () => {
        clearTimeout(timer);
        resolve();
      },
      { once: true },
    );
  });
}

// NotificationBell is the Web Console's notification center entry point
// (notification-service-design.md 7章): a bell button showing the current
// unread count (GetUnreadCount) that opens a dropdown of recent
// notifications (ListNotifications), lets the caller mark one or all as
// read, and stays live via a background WatchNotifications subscription
// that invalidates both queries as new notifications arrive.
export function NotificationBell({ apiClients }: NotificationBellProps): React.ReactElement {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const { org } = useParams();
  const [isOpen, setIsOpen] = useState(false);

  const unreadCountQuery = useQuery({
    queryKey: UNREAD_COUNT_QUERY_KEY,
    queryFn: async () => await apiClients.notification.getUnreadCount({}),
  });

  const listQuery = useQuery({
    queryKey: LIST_QUERY_KEY,
    queryFn: async () => await apiClients.notification.listNotifications({}),
    enabled: isOpen,
  });

  const invalidateAll = useCallback((): void => {
    queryClient.invalidateQueries({ queryKey: UNREAD_COUNT_QUERY_KEY });
    queryClient.invalidateQueries({ queryKey: LIST_QUERY_KEY });
  }, [queryClient]);

  const markAsReadMutation = useMutation({
    mutationFn: async (notificationId: string) => await apiClients.notification.markAsRead({ notificationId }),
    onSuccess: invalidateAll,
  });

  const markAllAsReadMutation = useMutation({
    mutationFn: async () => await apiClients.notification.markAllAsRead({}),
    onSuccess: invalidateAll,
  });

  // WatchNotifications only delivers notifications that occur after the
  // stream starts (notification.proto's WatchNotificationsRequest doc), so
  // this subscription is purely a live-update signal on top of the
  // GetUnreadCount/ListNotifications queries above, not their data source.
  // Each notification's payload is also published as a refetch hint for the
  // resource screens (ADR-0102); the bell itself knows nothing about
  // provisioning. When the stream drops it reconnects with backoff and
  // publishes a reconnect signal, since events were missed meanwhile.
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    (async () => {
      let attempt = 0;
      let reconnecting = false;
      while (!signal.aborted) {
        if (reconnecting) {
          invalidateAll();
          publishReconnect();
        }
        try {
          for await (const notification of apiClients.notification.watchNotifications({}, { signal })) {
            attempt = 0;
            invalidateAll();
            publishNotification(parseNotificationPayload(notification.payload));
          }
        } catch {
          // Stream ended or errored; fall through to the reconnect wait.
        }
        if (signal.aborted) return;
        await sleep(backoffIntervalMs(attempt), signal);
        attempt += 1;
        reconnecting = true;
      }
    })();
    return () => controller.abort();
  }, [apiClients, invalidateAll]);

  const unreadCount = unreadCountQuery.data?.unreadCount ?? 0n;

  return (
    <div className="relative">
      <button
        type="button"
        aria-label={
          unreadCount > 0n ? `${t("notifications.bell.label")} ${unreadCount}` : t("notifications.bell.label")
        }
        onClick={() => setIsOpen((open) => !open)}
        className="relative p-2 rounded hover:bg-muted"
      >
        <span aria-hidden="true">🔔</span>
        {unreadCount > 0n && (
          <span
            data-testid="notification-unread-badge"
            className="absolute -top-1 -right-1 min-w-4 rounded-full bg-destructive px-1 text-center text-xs text-destructive-foreground"
          >
            {unreadCount.toString()}
          </span>
        )}
      </button>

      {isOpen && (
        <div className="absolute right-0 z-10 mt-2 w-56 rounded border border-input bg-background shadow-lg">
          <div className="flex items-center justify-between border-b border-input p-2">
            <span className="text-sm font-medium">{t("notifications.bell.label")}</span>
            <button
              type="button"
              onClick={() => markAllAsReadMutation.mutate()}
              className="text-xs text-primary hover:underline"
            >
              {t("notifications.bell.markAllAsRead")}
            </button>
          </div>
          <ul className="max-h-96 overflow-auto">
            {listQuery.data?.notifications.map((notification: Notification) => (
              <li key={notification.notificationId} className="border-b border-input last:border-0">
                <button
                  type="button"
                  onClick={() => markAsReadMutation.mutate(notification.notificationId)}
                  className={`w-full p-2 text-left text-sm hover:bg-muted ${notification.readTime ? "text-muted-foreground" : "font-medium"}`}
                >
                  <div>{notification.eventType}</div>
                  <div className="text-xs text-muted-foreground">{notification.sourceService}</div>
                </button>
                {(() => {
                  const target = notificationTarget({
                    payload: notification.payload,
                    projectId: notification.projectId,
                    org,
                  });
                  if (!target) return null;
                  return (
                    <Link
                      to={target.path}
                      onClick={() => {
                        if (!notification.readTime) markAsReadMutation.mutate(notification.notificationId);
                        setIsOpen(false);
                      }}
                      className="block px-2 pb-2 text-xs text-primary hover:underline"
                    >
                      {t(`notifications.targetKind.${target.kind}`)}{" "}
                      <span className="font-mono">{target.id.slice(0, 12)}</span>
                    </Link>
                  );
                })()}
              </li>
            ))}
            {listQuery.data?.notifications.length === 0 && (
              <li className="p-4 text-center text-sm text-muted-foreground">{t("notifications.bell.empty")}</li>
            )}
          </ul>
        </div>
      )}
    </div>
  );
}
