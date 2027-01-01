import { Code, ConnectError } from "@connectrpc/connect";
import { AccessRequestStatus, type OperatorApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { AccessRequestQueue } from "./access-request-queue";

const request = (overrides: Record<string, unknown> = {}) => ({
  accessRequestId: "req-1",
  projectId: "proj-1",
  requester: { principalId: "user-1" },
  requestedRoleId: "role-1",
  status: AccessRequestStatus.PENDING,
  reason: "need access",
  ...overrides,
});

function mockApiClients(
  overrides: {
    requests?: unknown[];
    listError?: Error;
    userId?: string;
    withdraw?: ReturnType<typeof vi.fn>;
    create?: ReturnType<typeof vi.fn>;
  } = {},
): OperatorApiClients {
  return {
    iamAdmin: {
      listRoles: vi.fn().mockResolvedValue({
        roles: [
          { roleId: "role-1", name: "Editor" },
          { roleId: "role-2", name: "Viewer" },
        ],
      }),
    } as any,
    projectAdmin: {
      listProjects: vi.fn().mockResolvedValue({
        projects: [
          { projectId: "proj-1", name: "Project One" },
          { projectId: "proj-2", name: "Project Two" },
        ],
      }),
    } as any,
    iamPlatformAdmin: {
      listAccessRequests: overrides.listError
        ? vi.fn().mockRejectedValue(overrides.listError)
        : vi.fn().mockResolvedValue({ accessRequests: overrides.requests ?? [] }),
      whoAmI: vi.fn().mockResolvedValue({ userId: overrides.userId ?? "user-1", isOperator: true }),
      withdrawAccessRequest: overrides.withdraw ?? vi.fn().mockResolvedValue({}),
      createAccessRequest: overrides.create ?? vi.fn().mockResolvedValue({ accessRequestId: "req-9" }),
    } as any,
    auditPlatform: {} as any,
  };
}

describe("AccessRequestQueue", () => {
  it("lists every operator's access requests with a status badge", async () => {
    renderFeature(<AccessRequestQueue apiClients={mockApiClients({ requests: [request()] })} />);

    expect(await screen.findByText("proj-1")).toBeTruthy();
    expect(screen.getByText("user-1")).toBeTruthy();
    expect(screen.getByText("Pending")).toBeTruthy();
  });

  it("shows an empty state when there are none", async () => {
    renderFeature(<AccessRequestQueue apiClients={mockApiClients()} />);

    expect(await screen.findByText("No access requests")).toBeTruthy();
  });

  it("shows a retryable error when the queue fails to load", async () => {
    renderFeature(
      <AccessRequestQueue apiClients={mockApiClients({ listError: new ConnectError("down", Code.Unavailable) })} />,
    );

    expect(await screen.findByText("Could not load access requests")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("filters through the URL", async () => {
    const user = userEvent.setup();
    renderFeature(
      <AccessRequestQueue
        apiClients={mockApiClients({
          requests: [request(), request({ accessRequestId: "req-2", projectId: "proj-2", reason: "hotfix" })],
        })}
      />,
    );
    await screen.findByText("proj-2");

    await user.type(screen.getByRole("searchbox", { name: "Filter access requests" }), "hotfix");

    expect(screen.queryByText("proj-1")).toBeNull();
    expect(screen.getByTestId("location").textContent).toContain("q=hotfix");
  });

  it("offers withdraw only for the caller's own pending request", async () => {
    const requests = [
      request(),
      request({ accessRequestId: "req-2", projectId: "proj-2", requester: { principalId: "user-2" } }),
    ];
    renderFeature(<AccessRequestQueue apiClients={mockApiClients({ requests })} />);

    await screen.findByText("proj-2");
    await waitFor(() => expect(screen.getAllByRole("button", { name: "Withdraw" })).toHaveLength(1));
  });

  it("confirms before withdrawing and reports the result with a toast", async () => {
    const withdraw = vi.fn().mockResolvedValue({});
    const user = userEvent.setup();
    renderFeature(<AccessRequestQueue apiClients={mockApiClients({ requests: [request()], withdraw })} />);

    await user.click(await screen.findByRole("button", { name: "Withdraw" }));
    expect(withdraw).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Withdraw request" }));

    await waitFor(() => expect(withdraw).toHaveBeenCalledWith({ accessRequestId: "req-1" }));
    expect(await screen.findByText("Access request withdrawn")).toBeTruthy();
  });

  it("does not withdraw when the confirmation is cancelled", async () => {
    const withdraw = vi.fn();
    const user = userEvent.setup();
    renderFeature(<AccessRequestQueue apiClients={mockApiClients({ requests: [request()], withdraw })} />);

    await user.click(await screen.findByRole("button", { name: "Withdraw" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Cancel" }));

    expect(withdraw).not.toHaveBeenCalled();
  });

  it("shows the server's message in a toast when withdrawing fails", async () => {
    const withdraw = vi.fn().mockRejectedValue(new ConnectError("already decided", Code.FailedPrecondition));
    const user = userEvent.setup();
    renderFeature(<AccessRequestQueue apiClients={mockApiClients({ requests: [request()], withdraw })} />);

    await user.click(await screen.findByRole("button", { name: "Withdraw" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Withdraw request" }));

    expect(await screen.findByText(/already decided/)).toBeTruthy();
  });
});

describe("Request access dialog", () => {
  async function choose(
    user: ReturnType<typeof userEvent.setup>,
    dialog: HTMLElement,
    combobox: string,
    option: string,
  ) {
    await user.click(within(dialog).getByRole("combobox", { name: combobox }));
    await user.click(await screen.findByRole("option", { name: option }));
  }

  it("fetches roles unscoped so a requester without iam.roles.read can still pick one", async () => {
    const clients = mockApiClients();
    renderFeature(<AccessRequestQueue apiClients={clients} />);

    await waitFor(() => expect(clients.iamAdmin.listRoles).toHaveBeenCalledWith({}));
  });

  it("submits the request, closes the dialog and confirms with a toast", async () => {
    const create = vi.fn().mockResolvedValue({ accessRequestId: "req-9" });
    const clients = mockApiClients({ create });
    const user = userEvent.setup();
    renderFeature(<AccessRequestQueue apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Request access" }));
    const dialog = await screen.findByRole("dialog");
    await choose(user, dialog, "Project", "Project One (proj-1)");
    await choose(user, dialog, "Role", "Editor");
    await user.type(within(dialog).getByLabelText("Reason"), "Need access for deployment");
    await user.click(within(dialog).getByRole("button", { name: "Submit" }));

    await waitFor(() =>
      expect(create).toHaveBeenCalledWith({
        projectId: "proj-1",
        requestedRoleId: "role-1",
        reason: "Need access for deployment",
      }),
    );
    expect(await screen.findByText("Access request submitted")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("keeps submit disabled until every field is filled", async () => {
    const user = userEvent.setup();
    renderFeature(<AccessRequestQueue apiClients={mockApiClients()} />);

    await user.click(await screen.findByRole("button", { name: "Request access" }));
    const dialog = await screen.findByRole("dialog");

    expect((within(dialog).getByRole("button", { name: "Submit" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("shows the server's message inside the dialog when submitting fails", async () => {
    const create = vi.fn().mockRejectedValue(new ConnectError("quota exceeded", Code.FailedPrecondition));
    const user = userEvent.setup();
    renderFeature(<AccessRequestQueue apiClients={mockApiClients({ create })} />);

    await user.click(await screen.findByRole("button", { name: "Request access" }));
    const dialog = await screen.findByRole("dialog");
    await choose(user, dialog, "Project", "Project One (proj-1)");
    await choose(user, dialog, "Role", "Viewer");
    await user.type(within(dialog).getByLabelText("Reason"), "x");
    await user.click(within(dialog).getByRole("button", { name: "Submit" }));

    expect((await within(dialog).findByRole("alert")).textContent).toContain("quota exceeded");
  });
});
