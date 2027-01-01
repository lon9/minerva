import { type OperatorApiClients, Scope, Severity } from "@minerva/api-client";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { SendNotificationPanel } from "./send-notification-panel";

function createMockApiClients(overrides?: Partial<OperatorApiClients["notificationPlatform"]>): OperatorApiClients {
  return {
    iamAdmin: {} as any,
    projectAdmin: {
      listProjects: vi.fn().mockResolvedValue({ projects: [{ projectId: "project-1", name: "Project One" }] }),
    } as any,
    iamPlatformAdmin: {
      listAllUsers: vi.fn().mockResolvedValue({ users: [{ userId: "user-1", email: "user1@example.com" }] }),
      listProjectServiceAccounts: vi
        .fn()
        .mockResolvedValue({ serviceAccounts: [{ serviceAccountId: "sa-1", projectId: "project-1", name: "worker" }] }),
    } as any,
    auditPlatform: {} as any,
    notificationPlatform: {
      sendNotification: vi.fn().mockResolvedValue({ notificationId: "01ARZ3NDEKTSV4RRFFQ69G5FAV" }),
      ...overrides,
    } as any,
  };
}

function renderWithProviders(component: React.ReactElement) {
  return renderFeature(component);
}

async function pick(
  user: ReturnType<typeof userEvent.setup>,
  label: RegExp | string,
  option: RegExp | string,
): Promise<void> {
  await user.click(screen.getByRole("combobox", { name: label }));
  await user.click(await screen.findByRole("option", { name: option }));
}

describe("SendNotificationPanel", () => {
  it("defaults to the User scope and requires a user ID and message before Send is enabled", async () => {
    const apiClients = createMockApiClients();
    renderWithProviders(<SendNotificationPanel apiClients={apiClients} />);

    expect(screen.getByLabelText(/user id/i)).toBeTruthy();
    expect(screen.queryByLabelText(/project id/i)).toBeNull();
    const button = screen.getByRole("button", { name: /^send$/i }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
  });

  it("swaps the target input when Project is selected and hides it for Everyone", async () => {
    const apiClients = createMockApiClients();
    const user = userEvent.setup();
    renderWithProviders(<SendNotificationPanel apiClients={apiClients} />);

    await user.click(screen.getByRole("radio", { name: "Project" }));
    expect(screen.getByLabelText(/project id/i)).toBeTruthy();
    expect(screen.queryByLabelText(/user id/i)).toBeNull();

    await user.click(screen.getByRole("radio", { name: "Everyone" }));
    expect(screen.queryByLabelText(/project id/i)).toBeNull();
    expect(screen.queryByLabelText(/user id/i)).toBeNull();
  });

  it("sends a PRINCIPAL-scoped request and shows the returned notification ID", async () => {
    const sendNotification = vi.fn().mockResolvedValue({ notificationId: "01ARZ3NDEKTSV4RRFFQ69G5FAV" });
    const apiClients = createMockApiClients({ sendNotification });
    const user = userEvent.setup();
    renderWithProviders(<SendNotificationPanel apiClients={apiClients} />);

    await pick(user, /user id/i, /user1@example.com/i);
    await user.type(screen.getByLabelText(/message/i), "maintenance at 22:00 UTC");
    await user.click(screen.getByRole("button", { name: /^send$/i }));

    await waitFor(() => {
      expect(sendNotification).toHaveBeenCalledWith({
        scope: Scope.PRINCIPAL,
        severity: Severity.INFO,
        principalId: "user-1",
        projectId: "",
        message: "maintenance at 22:00 UTC",
      });
      expect(screen.getByText(/01ARZ3NDEKTSV4RRFFQ69G5FAV/)).toBeTruthy();
    });
  });

  it("lets the operator pick a Service Account after choosing its project, and sends a PRINCIPAL-scoped request with the service account's ID", async () => {
    const sendNotification = vi.fn().mockResolvedValue({ notificationId: "01ARZ3NDEKTSV4RRFFQ69G5FAV" });
    const apiClients = createMockApiClients({ sendNotification });
    const user = userEvent.setup();
    renderWithProviders(<SendNotificationPanel apiClients={apiClients} />);

    await user.click(screen.getByRole("radio", { name: "Service Account" }));
    await pick(user, /service account project/i, /Project One/i);
    await pick(user, /service account id/i, /worker/i);
    await user.type(screen.getByLabelText(/message/i), "rotating your secret");
    await user.click(screen.getByRole("button", { name: /^send$/i }));

    await waitFor(() => {
      expect(apiClients.iamPlatformAdmin.listProjectServiceAccounts).toHaveBeenCalledWith({ projectId: "project-1" });
      expect(sendNotification).toHaveBeenCalledWith({
        scope: Scope.PRINCIPAL,
        severity: Severity.INFO,
        principalId: "sa-1",
        projectId: "",
        message: "rotating your secret",
      });
    });
  });

  it("sends a PROJECT-scoped request using the project selected from the dropdown", async () => {
    const sendNotification = vi.fn().mockResolvedValue({ notificationId: "01ARZ3NDEKTSV4RRFFQ69G5FAV" });
    const apiClients = createMockApiClients({ sendNotification });
    const user = userEvent.setup();
    renderWithProviders(<SendNotificationPanel apiClients={apiClients} />);

    await user.click(screen.getByRole("radio", { name: "Project" }));
    await pick(user, /project id/i, /Project One/i);
    await user.type(screen.getByLabelText(/message/i), "maintenance window");
    await user.click(screen.getByRole("button", { name: /^send$/i }));

    await waitFor(() => {
      expect(sendNotification).toHaveBeenCalledWith({
        scope: Scope.PROJECT,
        severity: Severity.INFO,
        principalId: "",
        projectId: "project-1",
        message: "maintenance window",
      });
    });
  });

  it("sends the operator's chosen severity", async () => {
    const sendNotification = vi.fn().mockResolvedValue({ notificationId: "01ARZ3NDEKTSV4RRFFQ69G5FAV" });
    const apiClients = createMockApiClients({ sendNotification });
    const user = userEvent.setup();
    renderWithProviders(<SendNotificationPanel apiClients={apiClients} />);

    await user.click(screen.getByRole("radio", { name: "Everyone" }));
    await pick(user, /severity/i, "Error");
    await user.type(screen.getByLabelText(/message/i), "database is down");
    await user.click(screen.getByRole("button", { name: /^send$/i }));

    await waitFor(() => {
      expect(sendNotification).toHaveBeenCalledWith(expect.objectContaining({ severity: Severity.ERROR }));
    });
  });

  it("sends a GLOBAL-scoped request with no target ID", async () => {
    const sendNotification = vi.fn().mockResolvedValue({ notificationId: "01ARZ3NDEKTSV4RRFFQ69G5FAV" });
    const apiClients = createMockApiClients({ sendNotification });
    const user = userEvent.setup();
    renderWithProviders(<SendNotificationPanel apiClients={apiClients} />);

    await user.click(screen.getByRole("radio", { name: "Everyone" }));
    await user.type(screen.getByLabelText(/message/i), "scheduled downtime tonight");
    await user.click(screen.getByRole("button", { name: /^send$/i }));

    await waitFor(() => {
      expect(sendNotification).toHaveBeenCalledWith({
        scope: Scope.GLOBAL,
        severity: Severity.INFO,
        principalId: "",
        projectId: "",
        message: "scheduled downtime tonight",
      });
    });
  });

  it("shows the error message when sendNotification fails", async () => {
    const sendNotification = vi.fn().mockRejectedValue(new Error("boom"));
    const apiClients = createMockApiClients({ sendNotification });
    const user = userEvent.setup();
    renderWithProviders(<SendNotificationPanel apiClients={apiClients} />);

    await pick(user, /user id/i, /user1@example.com/i);
    await user.type(screen.getByLabelText(/message/i), "hi");
    await user.click(screen.getByRole("button", { name: /^send$/i }));

    expect(await screen.findByText(/boom/i)).toBeTruthy();
  });

  it("counts the message in bytes and blocks a message over the limit", async () => {
    const apiClients = createMockApiClients();
    const user = userEvent.setup();
    renderWithProviders(<SendNotificationPanel apiClients={apiClients} />);
    await user.click(screen.getByRole("radio", { name: "Everyone" }));

    await user.type(screen.getByLabelText(/message/i), "あ");
    expect(screen.getByText("3/128 bytes")).toBeTruthy();
    expect((screen.getByRole("button", { name: /^send$/i }) as HTMLButtonElement).disabled).toBe(false);

    await user.clear(screen.getByLabelText(/message/i));
    await user.click(screen.getByLabelText(/message/i));
    await user.paste("x".repeat(129));

    expect(screen.getByText("129/128 bytes")).toBeTruthy();
    expect((screen.getByRole("button", { name: /^send$/i }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("tells the operator the notification was sent", async () => {
    const apiClients = createMockApiClients();
    const user = userEvent.setup();
    renderWithProviders(<SendNotificationPanel apiClients={apiClients} />);
    await user.click(screen.getByRole("radio", { name: "Everyone" }));
    await user.type(screen.getByLabelText(/message/i), "hello");

    await user.click(screen.getByRole("button", { name: /^send$/i }));

    expect(await screen.findByRole("status")).toBeTruthy();
    expect(screen.getByText(/01ARZ3NDEKTSV4RRFFQ69G5FAV/)).toBeTruthy();
  });
});
