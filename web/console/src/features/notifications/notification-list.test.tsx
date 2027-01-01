import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, Severity } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { NotificationList } from "./notification-list";

function createMockApiClients(
  listNotifications = vi.fn().mockResolvedValue({ notifications: [], nextPageToken: "" }),
): ApiClients {
  return { notification: { listNotifications } } as unknown as ApiClients;
}

const renderList = (clients: ApiClients, route = "/notifications") =>
  renderFeature(<NotificationList apiClients={clients} />, { route });

const lastRequest = (clients: ApiClients) => (clients.notification.listNotifications as any).mock.calls.at(-1)[0];

describe("NotificationList", () => {
  it("fetches and renders notifications", async () => {
    const clients = createMockApiClients(
      vi.fn().mockResolvedValue({
        notifications: [
          {
            notificationId: "notif-1",
            eventType: "role_binding.deleted",
            sourceService: "iam",
            severity: Severity.WARNING,
            occurTime: { seconds: 1_700_000_000n, nanos: 0 },
          },
        ],
        nextPageToken: "",
      }),
    );

    renderList(clients);

    const row = (await screen.findByText("role_binding.deleted")).closest("tr") as HTMLElement;
    expect(within(row).getByText("Warning")).toBeTruthy();
    expect(within(row).getByText("iam")).toBeTruthy();
    expect(within(row).getByText("Unread")).toBeTruthy();
  });

  it("marks a notification that has been read", async () => {
    const clients = createMockApiClients(
      vi.fn().mockResolvedValue({
        notifications: [{ notificationId: "n", eventType: "x.y", severity: Severity.INFO, readTime: { seconds: 1n } }],
        nextPageToken: "",
      }),
    );

    renderList(clients);

    const row = (await screen.findByText("x.y")).closest("tr") as HTMLElement;
    expect(within(row).getByText("Read")).toBeTruthy();
  });

  it("shows an empty state when there are no notifications", async () => {
    renderList(createMockApiClients());

    expect(await screen.findByText("No notifications yet")).toBeTruthy();
  });

  it("sends the selected minimum severity to ListNotifications and keeps it in the URL", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderList(clients);
    await screen.findByText("No notifications yet");

    await user.click(screen.getByRole("combobox", { name: "Minimum severity" }));
    await user.click(await screen.findByRole("option", { name: "Warning and above" }));

    await waitFor(() =>
      expect(lastRequest(clients)).toEqual(expect.objectContaining({ minSeverity: Severity.WARNING })),
    );
    expect(screen.getByTestId("location").textContent).toContain("minSeverity=warning");
  });

  it("sends unread_only when the unread-only checkbox is checked", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderList(clients);
    await screen.findByText("No notifications yet");

    await user.click(screen.getByLabelText("Unread only"));

    await waitFor(() => expect(lastRequest(clients)).toEqual(expect.objectContaining({ unreadOnly: true })));
    expect(screen.getByTestId("location").textContent).toContain("unread=1");
  });

  it("restores the filters from a shared URL", async () => {
    const clients = createMockApiClients();

    renderList(clients, "/notifications?minSeverity=error&unread=1");

    await waitFor(() =>
      expect(lastRequest(clients)).toEqual(expect.objectContaining({ minSeverity: Severity.ERROR, unreadOnly: true })),
    );
    expect((screen.getByLabelText("Unread only") as HTMLInputElement).checked).toBe(true);
  });

  it("paginates using the next page token and back again", async () => {
    const listNotifications = vi
      .fn()
      .mockResolvedValueOnce({
        notifications: [{ notificationId: "notif-1", eventType: "page.one", severity: Severity.INFO }],
        nextPageToken: "cursor-2",
      })
      .mockResolvedValueOnce({
        notifications: [{ notificationId: "notif-2", eventType: "page.two", severity: Severity.INFO }],
        nextPageToken: "",
      })
      .mockResolvedValue({
        notifications: [{ notificationId: "notif-1", eventType: "page.one", severity: Severity.INFO }],
        nextPageToken: "cursor-2",
      });
    const clients = createMockApiClients(listNotifications);
    const user = userEvent.setup();
    renderList(clients);

    expect(await screen.findByText("page.one")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Previous page" }) as HTMLButtonElement).disabled).toBe(true);

    await user.click(screen.getByRole("button", { name: "Next page" }));

    expect(await screen.findByText("page.two")).toBeTruthy();
    expect(lastRequest(clients)).toEqual(expect.objectContaining({ pageToken: "cursor-2" }));

    await user.click(screen.getByRole("button", { name: "Previous page" }));

    expect(await screen.findByText("page.one")).toBeTruthy();
  });

  it("shows a retryable error when the list fails to load", async () => {
    const clients = createMockApiClients(vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable)));

    renderList(clients);

    expect(await screen.findByText("Could not load notifications")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("shows a friendly message instead of the raw server error when permission is denied", async () => {
    const clients = createMockApiClients(
      vi.fn().mockRejectedValue(new ConnectError("principal lacks notification.read", Code.PermissionDenied)),
    );

    renderList(clients);

    expect(await screen.findByText(/do not have permission/i)).toBeTruthy();
    expect(screen.queryByText(/principal lacks/i)).toBeNull();
  });

  describe("target and read actions", () => {
    const scopedRoute = "/o/acme-o1/p/p-1/notifications";
    const renderScoped = (clients: ApiClients) =>
      renderFeature(
        <Routes>
          <Route path="/o/:org/p/:project/notifications" element={<NotificationList apiClients={clients} />} />
        </Routes>,
        { route: scopedRoute },
      );
    const failedBuild = {
      notificationId: "n-build",
      eventType: "build.failed",
      sourceService: "build",
      severity: Severity.ERROR,
      projectId: "p-1",
      payload: '{"build_id":"bld-abcdefghij","environment_id":"e-1","reason":"BuildFailed"}',
    };

    it("links a notification to the resource it is about", async () => {
      const clients = {
        notification: {
          listNotifications: vi.fn().mockResolvedValue({ notifications: [failedBuild], nextPageToken: "" }),
        },
      } as unknown as ApiClients;

      renderScoped(clients);

      const row = (await screen.findByText("build.failed")).closest("tr") as HTMLElement;
      const link = within(row).getByRole("link", { name: /bld-abcd/ });
      expect(link.getAttribute("href")).toBe("/o/acme-o1/p/p-1/e/e-1/builds");
    });

    it("marks an unread notification as read from its row", async () => {
      const user = userEvent.setup();
      const markAsRead = vi.fn().mockResolvedValue({});
      const clients = {
        notification: {
          listNotifications: vi.fn().mockResolvedValue({ notifications: [failedBuild], nextPageToken: "" }),
          markAsRead,
        },
      } as unknown as ApiClients;
      renderScoped(clients);
      const row = (await screen.findByText("build.failed")).closest("tr") as HTMLElement;

      await user.click(within(row).getByRole("button", { name: "Mark as read" }));

      await waitFor(() => expect(markAsRead).toHaveBeenCalledWith({ notificationId: "n-build" }));
    });

    it("marks every notification as read from the page header", async () => {
      const user = userEvent.setup();
      const markAllAsRead = vi.fn().mockResolvedValue({});
      const clients = {
        notification: {
          listNotifications: vi.fn().mockResolvedValue({ notifications: [failedBuild], nextPageToken: "" }),
          markAllAsRead,
        },
      } as unknown as ApiClients;
      renderScoped(clients);
      await screen.findByText("build.failed");

      await user.click(screen.getByRole("button", { name: "Mark all as read" }));

      await waitFor(() => expect(markAllAsRead).toHaveBeenCalled());
    });
  });
});
