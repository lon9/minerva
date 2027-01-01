import { Code, ConnectError } from "@connectrpc/connect";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { accessRequest, createMockApiClients, IAM_ROUTE, PROJECT_ID, renderIam } from "./test-fixtures";

const ROUTE = `${IAM_ROUTE}/access-requests`;

const withRequests = (...requests: unknown[]) =>
  createMockApiClients({ iamAdmin: { listAccessRequests: vi.fn().mockResolvedValue({ accessRequests: requests }) } });

describe("AccessRequestList", () => {
  it("lists the project's access requests", async () => {
    const clients = withRequests(accessRequest());

    renderIam(clients, ROUTE);

    expect(await screen.findByText("Need access")).toBeTruthy();
    expect(screen.getByText("user-1")).toBeTruthy();
    expect(screen.getByText("Pending")).toBeTruthy();
    expect(clients.iamAdmin.listAccessRequests).toHaveBeenCalledWith({ projectId: PROJECT_ID });
  });

  it("shows an empty state when there are none", async () => {
    renderIam(withRequests(), ROUTE);

    expect(await screen.findByText("No access requests")).toBeTruthy();
  });

  it("shows a retryable error when the list fails to load", async () => {
    const clients = createMockApiClients({
      iamAdmin: { listAccessRequests: vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable)) },
    });

    renderIam(clients, ROUTE);

    expect(await screen.findByText("Could not load access requests")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("filters by requester, role or reason through the URL", async () => {
    const user = userEvent.setup();
    renderIam(
      withRequests(accessRequest(), accessRequest({ accessRequestId: "req-2", reason: "Deploy hotfix" })),
      ROUTE,
    );
    await screen.findByText("Deploy hotfix");

    await user.type(screen.getByRole("searchbox", { name: "Filter access requests" }), "hotfix");

    expect(screen.queryByText("Need access")).toBeNull();
    expect(screen.getByTestId("location").textContent).toContain("q=hotfix");
  });

  it("approves a pending request and confirms with a toast", async () => {
    const user = userEvent.setup();
    const clients = withRequests(accessRequest());
    renderIam(clients, ROUTE);

    await user.click(await screen.findByRole("button", { name: "Approve" }));

    await waitFor(() =>
      expect(clients.iamAdmin.approveAccessRequest).toHaveBeenCalledWith({ accessRequestId: "req-1" }),
    );
    expect(await screen.findByText("Access request approved")).toBeTruthy();
  });

  it("asks for confirmation before rejecting", async () => {
    const user = userEvent.setup();
    const clients = withRequests(accessRequest());
    renderIam(clients, ROUTE);

    await user.click(await screen.findByRole("button", { name: "Reject" }));
    expect(clients.iamAdmin.rejectAccessRequest).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Reject request" }));

    await waitFor(() =>
      expect(clients.iamAdmin.rejectAccessRequest).toHaveBeenCalledWith({ accessRequestId: "req-1" }),
    );
    expect(await screen.findByText("Access request rejected")).toBeTruthy();
  });

  it("does not reject when the confirmation is cancelled", async () => {
    const user = userEvent.setup();
    const clients = withRequests(accessRequest());
    renderIam(clients, ROUTE);

    await user.click(await screen.findByRole("button", { name: "Reject" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Cancel" }));

    expect(clients.iamAdmin.rejectAccessRequest).not.toHaveBeenCalled();
  });

  it("disables the decision buttons while a decision is in flight", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: {
        listAccessRequests: vi.fn().mockResolvedValue({ accessRequests: [accessRequest()] }),
        approveAccessRequest: vi.fn(() => new Promise((resolve) => setTimeout(() => resolve({}), 100))),
      },
    });
    renderIam(clients, ROUTE);

    const approve = await screen.findByRole("button", { name: "Approve" });
    await user.click(approve);

    expect(approve).toHaveProperty("disabled", true);
    expect(screen.getByRole("button", { name: "Reject" })).toHaveProperty("disabled", true);
  });

  it("shows the server's message in a toast when approving fails", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: {
        listAccessRequests: vi.fn().mockResolvedValue({ accessRequests: [accessRequest()] }),
        approveAccessRequest: vi.fn().mockRejectedValue(new Error("boom")),
      },
    });
    renderIam(clients, ROUTE);

    await user.click(await screen.findByRole("button", { name: "Approve" }));

    expect(await screen.findByText(/boom/)).toBeTruthy();
  });

  it("shows a friendly message instead of the raw server error when permission is denied", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: {
        listAccessRequests: vi.fn().mockResolvedValue({ accessRequests: [accessRequest()] }),
        approveAccessRequest: vi
          .fn()
          .mockRejectedValue(new ConnectError("principal lacks iam.accessRequests.approve", Code.PermissionDenied)),
      },
    });
    renderIam(clients, ROUTE);

    await user.click(await screen.findByRole("button", { name: "Approve" }));

    expect(await screen.findByText(/don't have permission/i)).toBeTruthy();
    expect(screen.queryByText(/principal lacks/i)).toBeNull();
  });

  it("labels a withdrawn request as Withdrawn and shows no decision date", async () => {
    renderIam(withRequests(accessRequest({ status: 4 })), ROUTE);

    expect(await screen.findByText("Withdrawn")).toBeTruthy();
    expect(screen.queryByText("Unknown")).toBeNull();
    expect(screen.queryByText(/1970/)).toBeNull();
    expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
  });

  it("shows when a decided request was decided", async () => {
    renderIam(withRequests(accessRequest({ status: 2, decideTime: { seconds: 1_700_000_000n } })), ROUTE);

    expect(await screen.findByText("Approved")).toBeTruthy();
    expect(screen.getByText(/^Decided /)).toBeTruthy();
  });
});
