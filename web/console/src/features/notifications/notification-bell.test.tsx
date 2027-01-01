import type { ApiClients } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import * as liveRefetch from "../../lib/live-refetch";
import { INITIAL_POLL_MS } from "../../lib/live-refetch";
import { NotificationBell } from "./notification-bell";

function emptyWatch(): AsyncIterable<any> {
  return {
    [Symbol.asyncIterator]() {
      return {
        next: () => new Promise(() => {}),
      };
    },
  };
}

function createMockApiClients(overrides?: Partial<ApiClients["notification"]>): ApiClients {
  return {
    iamAdmin: {} as any,
    iamAuthz: {} as any,
    projectAdmin: {} as any,
    audit: {} as any,
    notification: {
      getUnreadCount: vi.fn().mockResolvedValue({ unreadCount: 0n }),
      listNotifications: vi.fn().mockResolvedValue({ notifications: [], nextPageToken: "" }),
      markAsRead: vi.fn().mockResolvedValue({}),
      markAllAsRead: vi.fn().mockResolvedValue({ markedCount: 0n }),
      watchNotifications: vi.fn().mockImplementation(emptyWatch),
      ...overrides,
    } as any,
  };
}

function renderWithProviders(component: React.ReactElement) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/o/acme"]}>
        <Routes>
          <Route path="o/:org" element={component} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("NotificationBell", () => {
  it("shows the unread count from GetUnreadCount", async () => {
    const apiClients = createMockApiClients({
      getUnreadCount: vi.fn().mockResolvedValue({ unreadCount: 3n }),
    });

    renderWithProviders(<NotificationBell apiClients={apiClients} />);

    expect(await screen.findByText("3")).toBeTruthy();
  });

  it("shows no badge when there are no unread notifications", async () => {
    const apiClients = createMockApiClients({
      getUnreadCount: vi.fn().mockResolvedValue({ unreadCount: 0n }),
    });

    renderWithProviders(<NotificationBell apiClients={apiClients} />);

    await waitFor(() => expect(apiClients.notification.getUnreadCount).toHaveBeenCalled());
    expect(screen.queryByTestId("notification-unread-badge")).toBeNull();
  });

  it("loads and displays notifications when the bell is opened", async () => {
    const apiClients = createMockApiClients({
      listNotifications: vi.fn().mockResolvedValue({
        notifications: [{ notificationId: "notif-1", eventType: "project.created", sourceService: "project-admin" }],
        nextPageToken: "",
      }),
    });
    const user = userEvent.setup();

    renderWithProviders(<NotificationBell apiClients={apiClients} />);
    await user.click(await screen.findByRole("button", { name: /notifications/i }));

    expect(await screen.findByText("project.created")).toBeTruthy();
  });

  it("marks a notification as read when clicked and refetches the unread count", async () => {
    const apiClients = createMockApiClients({
      listNotifications: vi.fn().mockResolvedValue({
        notifications: [{ notificationId: "notif-1", eventType: "project.created", sourceService: "project-admin" }],
        nextPageToken: "",
      }),
      getUnreadCount: vi.fn().mockResolvedValueOnce({ unreadCount: 1n }).mockResolvedValue({ unreadCount: 0n }),
    });
    const user = userEvent.setup();

    renderWithProviders(<NotificationBell apiClients={apiClients} />);
    await user.click(await screen.findByRole("button", { name: /notifications/i }));
    await user.click(await screen.findByText("project.created"));

    await waitFor(() => expect(apiClients.notification.markAsRead).toHaveBeenCalledWith({ notificationId: "notif-1" }));
    await waitFor(() => expect(apiClients.notification.getUnreadCount).toHaveBeenCalledTimes(2));
  });

  it("marks every notification as read when 'mark all read' is clicked", async () => {
    const apiClients = createMockApiClients({
      listNotifications: vi.fn().mockResolvedValue({
        notifications: [{ notificationId: "notif-1", eventType: "project.created", sourceService: "project-admin" }],
        nextPageToken: "",
      }),
    });
    const user = userEvent.setup();

    renderWithProviders(<NotificationBell apiClients={apiClients} />);
    await user.click(await screen.findByRole("button", { name: /notifications/i }));
    await user.click(await screen.findByRole("button", { name: /mark all.*read/i }));

    await waitFor(() => expect(apiClients.notification.markAllAsRead).toHaveBeenCalledWith({}));
  });

  it("bumps the unread count when WatchNotifications streams a new notification", async () => {
    let pushNotification!: (n: any) => void;
    const watchNotifications = vi.fn().mockImplementation(
      (): AsyncIterable<any> => ({
        [Symbol.asyncIterator]() {
          let resolveNext: ((v: IteratorResult<any>) => void) | null = null;
          pushNotification = (n: any) => {
            if (resolveNext) {
              resolveNext({ value: n, done: false });
              resolveNext = null;
            }
          };
          return {
            next: () =>
              new Promise<IteratorResult<any>>((resolve) => {
                resolveNext = resolve;
              }),
          };
        },
      }),
    );
    const apiClients = createMockApiClients({
      getUnreadCount: vi.fn().mockResolvedValueOnce({ unreadCount: 0n }).mockResolvedValue({ unreadCount: 1n }),
      watchNotifications,
    });

    renderWithProviders(<NotificationBell apiClients={apiClients} />);
    await waitFor(() => expect(watchNotifications).toHaveBeenCalled());

    pushNotification({ notificationId: "notif-2", eventType: "project.created" });

    expect(await screen.findByText("1")).toBeTruthy();
  });
  it("publishes the parsed payload of each streamed notification as a refetch signal", async () => {
    const published = vi.spyOn(liveRefetch, "publishNotification");
    const watchNotifications = vi.fn().mockImplementation(
      (): AsyncIterable<any> => ({
        [Symbol.asyncIterator]() {
          let sent = false;
          return {
            next: () => {
              if (sent) return new Promise<IteratorResult<any>>(() => {});
              sent = true;
              return Promise.resolve({ value: { notificationId: "n", payload: '{"build_id":"b1"}' }, done: false });
            },
          };
        },
      }),
    );
    const apiClients = createMockApiClients({ watchNotifications });

    renderWithProviders(<NotificationBell apiClients={apiClients} />);

    await waitFor(() => expect(published).toHaveBeenCalledWith({ build_id: "b1" }));
    published.mockRestore();
  });

  it("reconnects with backoff after the stream ends and signals a refetch", async () => {
    const reconnected = vi.spyOn(liveRefetch, "publishReconnect");
    const watchNotifications = vi
      .fn()
      .mockImplementationOnce(
        (): AsyncIterable<any> => ({
          [Symbol.asyncIterator]: () => ({ next: () => Promise.reject(new Error("stream dropped")) }),
        }),
      )
      .mockImplementation(emptyWatch);
    const apiClients = createMockApiClients({ watchNotifications });

    renderWithProviders(<NotificationBell apiClients={apiClients} />);

    await waitFor(() => expect(watchNotifications).toHaveBeenCalledTimes(2), { timeout: INITIAL_POLL_MS * 3 });
    expect(reconnected).toHaveBeenCalledTimes(1);
    reconnected.mockRestore();
  });

  it("does not reconnect after unmount", async () => {
    const watchNotifications = vi.fn().mockImplementation(
      (): AsyncIterable<any> => ({
        [Symbol.asyncIterator]: () => ({ next: () => Promise.reject(new Error("stream dropped")) }),
      }),
    );
    const apiClients = createMockApiClients({ watchNotifications });

    const { unmount } = renderWithProviders(<NotificationBell apiClients={apiClients} />);
    await waitFor(() => expect(watchNotifications).toHaveBeenCalledTimes(1));
    unmount();
    await new Promise((resolve) => setTimeout(resolve, INITIAL_POLL_MS * 1.5));

    expect(watchNotifications).toHaveBeenCalledTimes(1);
  });
  it("links a notification to the resource it is about", async () => {
    const apiClients = createMockApiClients({
      listNotifications: vi.fn().mockResolvedValue({
        notifications: [
          {
            notificationId: "n1",
            eventType: "application.rollout.failed",
            sourceService: "orchestrator",
            projectId: "proj1",
            payload: JSON.stringify({ environment_id: "env1", application_id: "app1" }),
          },
        ],
        nextPageToken: "",
      }),
    });

    renderWithProviders(<NotificationBell apiClients={apiClients} />);
    await userEvent.click(screen.getByRole("button", { name: /notif/i }));

    const link = await screen.findByRole("link");
    expect(link.getAttribute("href")).toBe("/o/acme/p/proj1/e/env1/applications/app1");
  });
});
