import { Code, ConnectError } from "@connectrpc/connect";
import { PrincipalType } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { createMockApiClients, IAM_ROUTE, PROJECT_ID, renderIam, roleBinding } from "./test-fixtures";

const ROUTE = `${IAM_ROUTE}/role-bindings`;

const withBindings = (...roleBindings: unknown[]) =>
  createMockApiClients({ iamAdmin: { listRoleBindings: vi.fn().mockResolvedValue({ roleBindings }) } });

async function openCreateDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("button", { name: "Create role binding" }));
  return await screen.findByRole("dialog");
}

async function choose(user: ReturnType<typeof userEvent.setup>, dialog: HTMLElement, combobox: string, option: string) {
  await user.click(within(dialog).getByRole("combobox", { name: combobox }));
  await user.click(await screen.findByRole("option", { name: option }));
}

describe("RoleBindingList", () => {
  it("lists bindings with the principal and role shown by name", async () => {
    const clients = withBindings(roleBinding());

    renderIam(clients, ROUTE);

    const row = await screen.findByRole("row", { name: /user-1@example\.com/ });
    expect(within(row).getByText("User")).toBeTruthy();
    expect(within(row).getByText("Deployer")).toBeTruthy();
    expect(screen.queryByText("role-1")).toBeNull();
    expect(clients.iamAdmin.listRoleBindings).toHaveBeenCalledWith({ projectId: PROJECT_ID });
  });

  it("shows the raw id for a bound user outside the organization", async () => {
    renderIam(
      withBindings(roleBinding({ principal: { principalType: PrincipalType.USER, principalId: "outsider-id" } })),
      ROUTE,
    );

    expect(await screen.findByText("outsider-id")).toBeTruthy();
  });

  it("shows an empty state when there are none", async () => {
    renderIam(withBindings(), ROUTE);

    expect(await screen.findByText("No role bindings yet")).toBeTruthy();
  });

  it("shows a retryable error when the list fails to load", async () => {
    const clients = createMockApiClients({
      iamAdmin: { listRoleBindings: vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable)) },
    });

    renderIam(clients, ROUTE);

    expect(await screen.findByText("Could not load role bindings")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("filters by principal or role name through the URL", async () => {
    const user = userEvent.setup();
    renderIam(
      withBindings(
        roleBinding(),
        roleBinding({
          roleBindingId: "rb-2",
          roleId: "role-2",
          principal: { principalType: PrincipalType.USER, principalId: "other" },
        }),
      ),
      ROUTE,
    );
    await screen.findByText("Viewer");

    await user.type(screen.getByRole("searchbox", { name: "Filter role bindings" }), "deployer");

    expect(screen.queryByText("Viewer")).toBeNull();
    expect(screen.getByTestId("location").textContent).toContain("q=deployer");
  });

  it("offers only the selected organization's members in the user selector", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: {
        listUsers: vi.fn().mockImplementation(async ({ organizationId }: { organizationId: string }) => ({
          users:
            organizationId === "org-1"
              ? [{ userId: "user-1", email: "member@example.com" }]
              : [{ userId: "user-9", email: "other-org@example.com" }],
        })),
      },
    });
    renderIam(clients, ROUTE);

    const dialog = await openCreateDialog(user);
    await user.click(within(dialog).getByRole("combobox", { name: "Principal" }));

    const option = await screen.findByRole("option", { name: "member@example.com" });
    expect(screen.queryByRole("option", { name: "other-org@example.com" })).toBeNull();
    expect(clients.iamAdmin.listUsers).toHaveBeenCalledWith({ organizationId: "org-1", pageSize: 200 });
    // Pick it so the popup closes; an open popup leaks its body pointer-events lock into later tests.
    await user.click(option);
  });

  it("creates a binding for the selected user and role", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderIam(clients, ROUTE);

    const dialog = await openCreateDialog(user);
    await choose(user, dialog, "Principal", "user-1@example.com");
    await choose(user, dialog, "Role", "Deployer");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.iamAdmin.createRoleBinding).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        principal: { principalType: PrincipalType.USER, principalId: "user-1" },
        roleId: "role-1",
      }),
    );
    expect(await screen.findByText("Role binding created")).toBeTruthy();
  });

  it("creates a binding for a user outside the organization from a directly entered id", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderIam(clients, ROUTE);

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("User ID (outside the organization)"), " outsider-id ");
    await choose(user, dialog, "Role", "Deployer");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.iamAdmin.createRoleBinding).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        principal: { principalType: PrincipalType.USER, principalId: "outsider-id" },
        roleId: "role-1",
      }),
    );
  });

  it("creates a binding for a group, which has no direct id entry", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: { listGroups: vi.fn().mockResolvedValue({ groups: [{ groupId: "group-1", name: "platform-team" }] }) },
    });
    renderIam(clients, ROUTE);

    const dialog = await openCreateDialog(user);
    await choose(user, dialog, "Principal type", "Group");
    expect(within(dialog).queryByLabelText("User ID (outside the organization)")).toBeNull();
    await choose(user, dialog, "Principal", "platform-team");
    await choose(user, dialog, "Role", "Deployer");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.iamAdmin.createRoleBinding).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        principal: { principalType: PrincipalType.GROUP, principalId: "group-1" },
        roleId: "role-1",
      }),
    );
    expect(clients.iamAdmin.listGroups).toHaveBeenCalledWith({ projectId: PROJECT_ID });
  });

  it("shares with another Project by binding its project agent from a directly entered Project ID", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderIam(clients, ROUTE);

    const dialog = await openCreateDialog(user);
    await choose(user, dialog, "Principal type", "Project agent");
    expect(within(dialog).queryByLabelText("User ID (outside the organization)")).toBeNull();
    await user.type(within(dialog).getByLabelText("Project ID"), " project-b ");
    await choose(user, dialog, "Role", "Deployer");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.iamAdmin.createRoleBinding).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        principal: { principalType: PrincipalType.PROJECT_AGENT, principalId: "project-b" },
        roleId: "role-1",
      }),
    );
  });

  it("labels an existing project agent binding as a project agent", async () => {
    renderIam(
      withBindings(
        roleBinding({ principal: { principalType: PrincipalType.PROJECT_AGENT, principalId: "project-b" } }),
      ),
      ROUTE,
    );

    const row = await screen.findByRole("row", { name: /project-b/ });
    expect(within(row).getByText("Project agent")).toBeTruthy();
  });

  it("cannot be submitted until a principal and a role are chosen", async () => {
    const user = userEvent.setup();
    renderIam(createMockApiClients(), ROUTE);

    const dialog = await openCreateDialog(user);

    expect((within(dialog).getByRole("button", { name: "Create" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("keeps the dialog open and shows a friendly message when permission is denied", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: {
        createRoleBinding: vi
          .fn()
          .mockRejectedValue(new ConnectError("principal lacks iam.roleBindings.create", Code.PermissionDenied)),
      },
    });
    renderIam(clients, ROUTE);

    const dialog = await openCreateDialog(user);
    await choose(user, dialog, "Principal", "user-1@example.com");
    await choose(user, dialog, "Role", "Deployer");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByText(/don't have permission/i)).toBeTruthy();
    expect(screen.queryByText(/principal lacks/i)).toBeNull();
  });

  it("does not let a system-managed binding be deleted", async () => {
    const clients = withBindings(roleBinding({ systemManaged: true }));

    renderIam(clients, ROUTE);

    const row = await screen.findByRole("row", { name: /user-1@example\.com/ });
    const button = within(row).getByRole("button", { name: "Delete role binding for user-1@example.com" });
    expect((button as HTMLButtonElement).disabled).toBe(true);
    expect(within(row).getByText("Managed by the system")).toBeTruthy();
  });

  it("deletes a binding after confirmation", async () => {
    const user = userEvent.setup();
    const clients = withBindings(roleBinding());
    renderIam(clients, ROUTE);

    await user.click(await screen.findByRole("button", { name: "Delete role binding for user-1@example.com" }));
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Delete role binding" }),
    );

    await waitFor(() => expect(clients.iamAdmin.deleteRoleBinding).toHaveBeenCalledWith({ roleBindingId: "rb-1" }));
    expect(await screen.findByText("Role binding deleted")).toBeTruthy();
  });

  it("shows the server's reason in a toast when deletion fails", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: {
        listRoleBindings: vi.fn().mockResolvedValue({ roleBindings: [roleBinding()] }),
        deleteRoleBinding: vi.fn().mockRejectedValue(new ConnectError("last admin", Code.FailedPrecondition)),
      },
    });
    renderIam(clients, ROUTE);

    await user.click(await screen.findByRole("button", { name: "Delete role binding for user-1@example.com" }));
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Delete role binding" }),
    );

    expect(await screen.findByText(/last admin/)).toBeTruthy();
  });
});
