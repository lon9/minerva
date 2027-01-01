import type { Client } from "../client.js";
import { NotificationService } from "../gen/paas/notification/v1/notification_pb.js";
import { type In, listAll } from "./util.js";

/** 1:1 wrapper over NotificationService. Counts are bigint, as in the proto (int64). */
export function notificationClient(client: Client) {
  const svc = client.service(NotificationService);
  return {
    listNotifications: (req: Omit<In<typeof svc.listNotifications>, "pageToken"> = {}) =>
      listAll(req, async (r) => {
        const res = await svc.listNotifications(r);
        return { items: res.notifications, nextPageToken: res.nextPageToken };
      }),
    /** Server stream of new notifications; aborting `signal` or leaving the loop closes it. */
    watchNotifications: (signal?: AbortSignal) => svc.watchNotifications({}, { signal }),
    markAsRead: async (req: In<typeof svc.markAsRead>): Promise<void> => {
      await svc.markAsRead(req);
    },
    /** Marks everything read and returns how many were marked. */
    markAllAsRead: async (): Promise<bigint> => (await svc.markAllAsRead({})).markedCount,
    getUnreadCount: async (): Promise<bigint> => (await svc.getUnreadCount({})).unreadCount,

    createDestination: async (req: In<typeof svc.createDestination>) => (await svc.createDestination(req)).destination,
    listDestinations: async (req: In<typeof svc.listDestinations>) => (await svc.listDestinations(req)).destinations,
    getDestination: async (req: In<typeof svc.getDestination>) => (await svc.getDestination(req)).destination,
    updateDestination: async (req: In<typeof svc.updateDestination>) => (await svc.updateDestination(req)).destination,
    deleteDestination: async (req: In<typeof svc.deleteDestination>): Promise<void> => {
      await svc.deleteDestination(req);
    },
    testDestination: (req: In<typeof svc.testDestination>) => svc.testDestination(req),
  };
}

export type NotificationClient = ReturnType<typeof notificationClient>;
