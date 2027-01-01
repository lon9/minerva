import { Code, ConnectError } from "@connectrpc/connect";
import { RoleType } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { createMockApiClients, IAM_ROUTE, PROJECT_ID, renderIam } from "./test-fixtures";

const ROUTE = `${IAM_ROUTE}/roles`;

const owner = { roleId: "role-owner", type: RoleType.BASIC, name: "owner", permissionKeys: ["project.admin"] };
const deployer = {
  roleId: "role-1",
  type: RoleType.CUSTOM,
  projectId: PROJECT_ID,
  name: "deployer",
  permissionKeys: ["application.deploy"],
  etag: "role-etag",
};
const permissions = [
  { service: "application", permissionKey: "application.deploy" },
  { service: "application", permissionKey: "application.view" },
  { service: "iam", permissionKey: "user.get" },
];

const withRoles = (roles: unknown[], extra: Record<string, unknown> = {}) =>
  createMockApiClients({
    iamAdmin: {
      listRoles: vi.fn().mockResolvedValue({ roles }),
      listPermissions: vi.fn().mockResolvedValue({ permissions }),
      createCustomRole: vi.fn().mockResolvedValue(deployer),
      updateCustomRole: vi.fn().mockResolvedValue(deployer),
      deleteCustomRole: vi.fn().mockResolvedValue({}),
      ...extra,
    },
  });

async function openCreateDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("button", { name: "Create custom role" }));
  return await screen.findByRole("dialog");
}

describe("RoleList", () => {
  it("lists roles scoped to the project with their type and permission count", async () => {
    const clients = withRoles([owner, deployer]);

    renderIam(clients, ROUTE);

    const ownerRow = await screen.findByRole("row", { name: /owner/ });
    expect(within(ownerRow).getByText("Basic")).toBeTruthy();
    const deployerRow = screen.getByRole("row", { name: /deployer/ });
    expect(within(deployerRow).getByText("Custom")).toBeTruthy();
    expect(within(deployerRow).getByText("application.deploy")).toBeTruthy();
    expect(clients.iamAdmin.listRoles).toHaveBeenCalledWith({ projectId: PROJECT_ID });
  });

  it("offers edit and delete only for custom roles", async () => {
    renderIam(withRoles([owner, deployer]), ROUTE);

    const ownerRow = await screen.findByRole("row", { name: /owner/ });
    expect(within(ownerRow).queryByRole("button")).toBeNull();
    const deployerRow = screen.getByRole("row", { name: /deployer/ });
    expect(within(deployerRow).getByRole("button", { name: "Edit role deployer" })).toBeTruthy();
    expect(within(deployerRow).getByRole("button", { name: "Delete role deployer" })).toBeTruthy();
  });

  it("shows an empty state when there are no roles", async () => {
    renderIam(withRoles([]), ROUTE);

    expect(await screen.findByText("No roles yet")).toBeTruthy();
  });

  it("shows a retryable error when the list fails to load", async () => {
    const clients = withRoles([], { listRoles: vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable)) });

    renderIam(clients, ROUTE);

    expect(await screen.findByText("Could not load roles")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("filters by role name through the URL", async () => {
    const user = userEvent.setup();
    renderIam(withRoles([owner, deployer]), ROUTE);
    await screen.findByText("owner");

    await user.type(screen.getByRole("searchbox", { name: "Filter roles" }), "deploy");

    expect(screen.queryByText("owner")).toBeNull();
    expect(screen.getByTestId("location").textContent).toContain("q=deploy");
  });

  it("groups the permission picker by registering service", async () => {
    const user = userEvent.setup();
    renderIam(withRoles([]), ROUTE);

    const dialog = await openCreateDialog(user);

    expect(await within(dialog).findByText("application")).toBeTruthy();
    expect(within(dialog).getByText("iam")).toBeTruthy();
    expect(within(dialog).getByLabelText("application.deploy")).toBeTruthy();
    expect(within(dialog).getByLabelText("user.get")).toBeTruthy();
  });

  it("filters the permission picker by search text", async () => {
    const user = userEvent.setup();
    renderIam(withRoles([]), ROUTE);
    const dialog = await openCreateDialog(user);
    await within(dialog).findByLabelText("application.deploy");

    await user.type(within(dialog).getByLabelText("Search permissions"), "user.");

    expect(within(dialog).queryByLabelText("application.deploy")).toBeNull();
    expect(within(dialog).getByLabelText("user.get")).toBeTruthy();
  });

  it("creates a custom role with the selected permission keys", async () => {
    const user = userEvent.setup();
    const clients = withRoles([]);
    renderIam(clients, ROUTE);

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Role name"), "deployer");
    await user.click(await within(dialog).findByLabelText("application.deploy"));
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.iamAdmin.createCustomRole).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        name: "deployer",
        permissionKeys: ["application.deploy"],
      }),
    );
    expect(await screen.findByText("Role created")).toBeTruthy();
  });

  it("cannot be submitted without a name", async () => {
    const user = userEvent.setup();
    renderIam(withRoles([]), ROUTE);

    const dialog = await openCreateDialog(user);

    expect((within(dialog).getByRole("button", { name: "Create" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("loads a custom role into the dialog for editing and submits an update", async () => {
    const user = userEvent.setup();
    const clients = withRoles([deployer]);
    renderIam(clients, ROUTE);

    await user.click(await screen.findByRole("button", { name: "Edit role deployer" }));
    const dialog = await screen.findByRole("dialog");
    const nameInput = within(dialog).getByLabelText("Role name") as HTMLInputElement;
    expect(nameInput.value).toBe("deployer");
    expect(((await within(dialog).findByLabelText("application.deploy")) as HTMLInputElement).checked).toBe(true);

    await user.clear(nameInput);
    await user.type(nameInput, "deployer-updated");
    await user.click(within(dialog).getByLabelText("application.view"));
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(clients.iamAdmin.updateCustomRole).toHaveBeenCalledWith({
        roleId: "role-1",
        resource: {
          name: "deployer-updated",
          permissionKeys: ["application.deploy", "application.view"],
          etag: "role-etag",
        },
        updateMask: { paths: ["name", "permission_keys"] },
      }),
    );
    expect(await screen.findByText("Role updated")).toBeTruthy();
  });

  it("starts an empty form after editing and then creating", async () => {
    const user = userEvent.setup();
    renderIam(withRoles([deployer]), ROUTE);
    await user.click(await screen.findByRole("button", { name: "Edit role deployer" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Cancel" }));

    const dialog = await openCreateDialog(user);

    expect((within(dialog).getByLabelText("Role name") as HTMLInputElement).value).toBe("");
  });

  it("deletes a custom role after confirmation", async () => {
    const user = userEvent.setup();
    const clients = withRoles([deployer]);
    renderIam(clients, ROUTE);

    await user.click(await screen.findByRole("button", { name: "Delete role deployer" }));
    const confirm = await screen.findByRole("alertdialog");
    await user.type(within(confirm).getByLabelText(/Type deployer to confirm/), "deployer");
    await user.click(within(confirm).getByRole("button", { name: "Delete role" }));

    await waitFor(() => expect(clients.iamAdmin.deleteCustomRole).toHaveBeenCalledWith({ roleId: "role-1" }));
    expect(await screen.findByText("Role deleted")).toBeTruthy();
  });

  it("shows the server's reason in a toast when deletion fails", async () => {
    const user = userEvent.setup();
    const clients = withRoles([deployer], {
      deleteCustomRole: vi.fn().mockRejectedValue(new ConnectError("role is still bound", Code.FailedPrecondition)),
    });
    renderIam(clients, ROUTE);

    await user.click(await screen.findByRole("button", { name: "Delete role deployer" }));
    const confirm = await screen.findByRole("alertdialog");
    await user.type(within(confirm).getByLabelText(/Type deployer to confirm/), "deployer");
    await user.click(within(confirm).getByRole("button", { name: "Delete role" }));

    expect(await screen.findByText(/role is still bound/)).toBeTruthy();
  });

  it("keeps the dialog open and shows a friendly message when permission is denied", async () => {
    const user = userEvent.setup();
    const clients = withRoles([], {
      createCustomRole: vi
        .fn()
        .mockRejectedValue(new ConnectError("principal lacks iam.roles.create", Code.PermissionDenied)),
    });
    renderIam(clients, ROUTE);

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Role name"), "deployer");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByText(/don't have permission/i)).toBeTruthy();
    expect(screen.queryByText(/principal lacks/i)).toBeNull();
  });
});
