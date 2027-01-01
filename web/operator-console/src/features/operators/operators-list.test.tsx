import { Code, ConnectError } from "@connectrpc/connect";
import type { OperatorApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { OperatorsList } from "./operators-list";

const USERS = [
  { userId: "user-1", email: "user-1@example.com" },
  { userId: "user-2", email: "user-2@example.com" },
  { userId: "user-3", email: "user-3@example.com" },
];

function mockApiClients(overrides: Record<string, unknown> = {}): OperatorApiClients {
  return {
    iamAdmin: {} as any,
    projectAdmin: {} as any,
    iamPlatformAdmin: {
      listOperators: vi.fn().mockResolvedValue({ userIds: ["user-1", "user-2"] }),
      listAllUsers: vi.fn().mockResolvedValue({ users: USERS }),
      grantOperator: vi.fn().mockResolvedValue({}),
      revokeOperator: vi.fn().mockResolvedValue({}),
      ...overrides,
    } as any,
    auditPlatform: {} as any,
  };
}

describe("OperatorsList", () => {
  it("lists registered operators with their email alongside the user id", async () => {
    renderFeature(<OperatorsList apiClients={mockApiClients()} />);

    expect(await screen.findByText("user-1@example.com")).toBeTruthy();
    expect(screen.getByText("user-2@example.com")).toBeTruthy();
    expect(screen.getByText("user-1")).toBeTruthy();
  });

  it("shows an empty state when there are no operators", async () => {
    renderFeature(
      <OperatorsList apiClients={mockApiClients({ listOperators: vi.fn().mockResolvedValue({ userIds: [] }) })} />,
    );

    expect(await screen.findByText("No operators")).toBeTruthy();
  });

  it("shows a retryable error when the list fails to load", async () => {
    const listOperators = vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable));
    renderFeature(<OperatorsList apiClients={mockApiClients({ listOperators })} />);

    expect(await screen.findByText("Could not load operators")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("filters through the URL", async () => {
    const user = userEvent.setup();
    renderFeature(<OperatorsList apiClients={mockApiClients()} />);
    await screen.findByText("user-2@example.com");

    await user.type(screen.getByRole("searchbox", { name: "Filter operators" }), "user-2");

    expect(screen.queryByText("user-1@example.com")).toBeNull();
    expect(screen.getByTestId("location").textContent).toContain("q=user-2");
  });

  it("grants Operator to the user picked in the dialog and confirms with a toast", async () => {
    const clients = mockApiClients();
    const user = userEvent.setup();
    renderFeature(<OperatorsList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Grant Operator" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("combobox", { name: "User" }));
    await user.click(await screen.findByRole("option", { name: "user-3@example.com (user-3)" }));
    await user.click(within(dialog).getByRole("button", { name: "Grant Operator" }));

    await waitFor(() => expect(clients.iamPlatformAdmin.grantOperator).toHaveBeenCalledWith({ userId: "user-3" }));
    expect(await screen.findByText("Operator granted")).toBeTruthy();
  });

  it("keeps grant disabled until a user is picked", async () => {
    const user = userEvent.setup();
    renderFeature(<OperatorsList apiClients={mockApiClients()} />);

    await user.click(await screen.findByRole("button", { name: "Grant Operator" }));
    const dialog = await screen.findByRole("dialog");

    expect((within(dialog).getByRole("button", { name: "Grant Operator" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("confirms before revoking and reports the result with a toast", async () => {
    const clients = mockApiClients();
    const user = userEvent.setup();
    renderFeature(<OperatorsList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Revoke user-1@example.com" }));
    expect(clients.iamPlatformAdmin.revokeOperator).not.toHaveBeenCalled();
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Revoke Operator" }));

    await waitFor(() => expect(clients.iamPlatformAdmin.revokeOperator).toHaveBeenCalledWith({ userId: "user-1" }));
    expect(await screen.findByText("Operator revoked")).toBeTruthy();
  });

  it("shows the server's last-operator error in a toast when revoking fails", async () => {
    const revokeOperator = vi
      .fn()
      .mockRejectedValue(new ConnectError("cannot revoke the last remaining operator", Code.FailedPrecondition));
    const user = userEvent.setup();
    renderFeature(<OperatorsList apiClients={mockApiClients({ revokeOperator })} />);

    await user.click(await screen.findByRole("button", { name: "Revoke user-1@example.com" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Revoke Operator" }));

    expect(await screen.findByText(/cannot revoke the last remaining operator/)).toBeTruthy();
  });
});
