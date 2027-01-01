import type { OperatorApiClients } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { NotificationBell } from "./notification-bell";

function emptyWatch(): AsyncIterable<any> {
  return {
    [Symbol.asyncIterator]() {
      return { next: () => new Promise(() => {}) };
    },
  };
}

function createMockApiClients(overrides?: Partial<OperatorApiClients["notificationPlatform"]>): OperatorApiClients {
  return {
    iamAdmin: {} as any,
    projectAdmin: {} as any,
    iamPlatformAdmin: {} as any,
    auditPlatform: {} as any,
    notificationPlatform: {
      listNotifications: vi.fn().mockResolvedValue({ notifications: [], nextPageToken: "" }),
      markAsRead: vi.fn().mockResolvedValue({}),
      watchNotifications: vi.fn().mockImplementation(emptyWatch),
      ...overrides,
    } as any,
  };
}

function renderWithProviders(component: React.ReactElement) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(<QueryClientProvider client={queryClient}>{component}</QueryClientProvider>);
}

describe("NotificationBell (Operator Console)", () => {
  it("shows the unread count derived from ListNotifications(unreadOnly: true)", async () => {
    const apiClients = createMockApiClients({
      listNotifications: vi
        .fn()
        .mockImplementation(async (req: any) =>
          req.unreadOnly
            ? { notifications: [{ notificationId: "n1" }, { notificationId: "n2" }], nextPageToken: "" }
            : { notifications: [], nextPageToken: "" },
        ),
    });

    renderWithProviders(<NotificationBell apiClients={apiClients} />);

    expect(await screen.findByText("2")).toBeTruthy();
  });

  it("shows no badge when there are no unread notifications", async () => {
    const apiClients = createMockApiClients();

    renderWithProviders(<NotificationBell apiClients={apiClients} />);

    await waitFor(() => expect(apiClients.notificationPlatform.listNotifications).toHaveBeenCalled());
    expect(screen.queryByTestId("notification-unread-badge")).toBeNull();
  });

  it("loads and displays notifications when the bell is opened", async () => {
    const apiClients = createMockApiClients({
      listNotifications: vi.fn().mockImplementation(async (req: any) =>
        req.unreadOnly
          ? { notifications: [], nextPageToken: "" }
          : {
              notifications: [
                { notificationId: "notif-1", eventType: "iam.operators.grant", sourceService: "iam-admin" },
              ],
              nextPageToken: "",
            },
      ),
    });
    const user = userEvent.setup();

    renderWithProviders(<NotificationBell apiClients={apiClients} />);
    await user.click(await screen.findByRole("button", { name: /notifications/i }));

    expect(await screen.findByText("iam.operators.grant")).toBeTruthy();
  });

  it("marks a notification as read when clicked", async () => {
    const apiClients = createMockApiClients({
      listNotifications: vi.fn().mockImplementation(async (req: any) =>
        req.unreadOnly
          ? { notifications: [], nextPageToken: "" }
          : {
              notifications: [
                { notificationId: "notif-1", eventType: "iam.operators.grant", sourceService: "iam-admin" },
              ],
              nextPageToken: "",
            },
      ),
    });
    const user = userEvent.setup();

    renderWithProviders(<NotificationBell apiClients={apiClients} />);
    await user.click(await screen.findByRole("button", { name: /notifications/i }));
    await user.click(await screen.findByText("iam.operators.grant"));

    await waitFor(() =>
      expect(apiClients.notificationPlatform.markAsRead).toHaveBeenCalledWith({ notificationId: "notif-1" }),
    );
  });

  it("opens the watch stream again after the server ends it", async () => {
    const ended = {
      [Symbol.asyncIterator]: () => ({ next: async () => ({ done: true, value: undefined }) }),
    };
    const watchNotifications = vi
      .fn()
      .mockImplementationOnce(() => ended)
      .mockImplementation(emptyWatch);
    const apiClients = createMockApiClients({ watchNotifications });

    renderWithProviders(<NotificationBell apiClients={apiClients} />);

    await waitFor(() => expect(watchNotifications).toHaveBeenCalledTimes(2), { timeout: 3000 });
  });
});
