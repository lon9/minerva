import type { Notification, OperatorApiClients } from "@minerva/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useCallback, useEffect, useState } from "react";

interface NotificationBellProps {
  apiClients: OperatorApiClients;
}

const UNREAD_QUERY_KEY = ["operator-notification-unread"];
const LIST_QUERY_KEY = ["operator-notifications-list"];
const MAX_RECONNECT_DELAY_MS = 30_000;

// NotificationBell is Operator Console's notification center entry point
// (notification-service-design.md 7章), backed by
// NotificationPlatformAdminService rather than Tenant Console's
// NotificationService. That service intentionally exposes a smaller surface
// (ListNotifications/WatchNotifications/MarkAsRead only - no
// GetUnreadCount, no MarkAllAsRead), so unlike the tenant bell:
//  - the unread count is derived from ListNotifications(unreadOnly: true)'s
//    first page rather than a dedicated count RPC (an approximation that is
//    accurate for the realistic single-digit/low-double-digit Operator
//    notification volumes this is meant for);
//  - there is no "mark all as read" action.
export function NotificationBell({ apiClients }: NotificationBellProps): React.ReactElement {
  const queryClient = useQueryClient();
  const [isOpen, setIsOpen] = useState(false);

  const unreadQuery = useQuery({
    queryKey: UNREAD_QUERY_KEY,
    queryFn: async () => await apiClients.notificationPlatform.listNotifications({ unreadOnly: true }),
  });

  const listQuery = useQuery({
    queryKey: LIST_QUERY_KEY,
    queryFn: async () => await apiClients.notificationPlatform.listNotifications({}),
    enabled: isOpen,
  });

  const invalidateAll = useCallback((): void => {
    queryClient.invalidateQueries({ queryKey: UNREAD_QUERY_KEY });
    queryClient.invalidateQueries({ queryKey: LIST_QUERY_KEY });
  }, [queryClient]);

  const markAsReadMutation = useMutation({
    mutationFn: async (notificationId: string) => await apiClients.notificationPlatform.markAsRead({ notificationId }),
    onSuccess: invalidateAll,
  });

  // See Tenant Console's NotificationBell for why this is a live-update
  // signal only, not the queries' data source. The server ends the stream when
  // the token expires, so it is opened again and the queries are refetched for
  // whatever arrived in between.
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    (async () => {
      let attempt = 0;
      while (!signal.aborted) {
        try {
          for await (const _notification of apiClients.notificationPlatform.watchNotifications({}, { signal })) {
            attempt = 0;
            invalidateAll();
          }
        } catch {
          // Stream errored or was aborted; fall through to the reconnect wait.
        }
        if (signal.aborted) return;
        await new Promise((resolve) => setTimeout(resolve, Math.min(1000 * 2 ** attempt, MAX_RECONNECT_DELAY_MS)));
        attempt += 1;
        if (!signal.aborted) invalidateAll();
      }
    })();
    return () => controller.abort();
  }, [apiClients, invalidateAll]);

  const unreadCount = unreadQuery.data?.notifications.length ?? 0;

  return (
    <div className="relative">
      <button
        type="button"
        aria-label={unreadCount > 0 ? `Notifications ${unreadCount}` : "Notifications"}
        onClick={() => setIsOpen((open) => !open)}
        className="relative p-2 rounded hover:bg-muted"
      >
        <span aria-hidden="true">🔔</span>
        {unreadCount > 0 && (
          <span
            data-testid="notification-unread-badge"
            className="absolute -top-1 -right-1 min-w-4 rounded-full bg-destructive px-1 text-center text-xs text-destructive-foreground"
          >
            {unreadCount}
          </span>
        )}
      </button>

      {isOpen && (
        <div className="absolute right-0 z-10 mt-2 w-56 rounded border border-input bg-background shadow-lg">
          <div className="border-b border-input p-2 text-sm font-medium">Notifications</div>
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
              </li>
            ))}
            {listQuery.data?.notifications.length === 0 && (
              <li className="p-4 text-center text-sm text-muted-foreground">No notifications</li>
            )}
          </ul>
        </div>
      )}
    </div>
  );
}
