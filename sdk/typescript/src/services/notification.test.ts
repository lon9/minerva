import { afterEach, describe, expect, test } from "vitest";
import { NotificationService } from "../gen/paas/notification/v1/notification_pb.js";
import { notificationClient } from "./notification.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

async function setup(impl: Parameters<typeof serveForTest<typeof NotificationService>>[1]) {
  const { client, close } = await serveForTest(NotificationService, impl);
  closers.push(close);
  return notificationClient(client);
}

describe("notificationClient", () => {
  test("listNotifications passes unreadOnly and follows pages", async () => {
    // Arrange
    const seen: boolean[] = [];
    const n = await setup({
      listNotifications(req) {
        seen.push(req.unreadOnly);
        return req.pageToken
          ? { notifications: [{ notificationId: "2" }], nextPageToken: "" }
          : { notifications: [{ notificationId: "1" }], nextPageToken: "n" };
      },
    });

    // Act
    const ids: string[] = [];
    for await (const x of n.listNotifications({ unreadOnly: true })) ids.push(x.notificationId);

    // Assert
    expect(ids).toEqual(["1", "2"]);
    expect(seen).toEqual([true, true]);
  });

  test("watchNotifications yields streamed notifications until the server ends", async () => {
    // Arrange
    const n = await setup({
      async *watchNotifications() {
        yield { notificationId: "a" };
        yield { notificationId: "b" };
      },
    });

    // Act
    const ids: string[] = [];
    for await (const x of n.watchNotifications()) ids.push(x.notificationId);

    // Assert
    expect(ids).toEqual(["a", "b"]);
  });

  test("counts and destination wrappers unwrap the responses", async () => {
    // Arrange
    const n = await setup({
      markAllAsRead: () => ({ markedCount: 3n }),
      getUnreadCount: () => ({ unreadCount: 5n }),
      markAsRead: () => ({}),
      createDestination: () => ({ destination: { destinationId: "d" } }),
      listDestinations: () => ({ destinations: [{ destinationId: "d" }] }),
      deleteDestination: () => ({}),
    });

    // Act / Assert
    expect(await n.markAllAsRead()).toBe(3n);
    expect(await n.getUnreadCount()).toBe(5n);
    await expect(n.markAsRead({ notificationId: "x" })).resolves.toBeUndefined();
    expect((await n.createDestination({ projectId: "p" }))?.destinationId).toBe("d");
    expect((await n.listDestinations({ projectId: "p" })).length).toBe(1);
    await expect(n.deleteDestination({ projectId: "p", destinationId: "d" })).resolves.toBeUndefined();
  });
});
