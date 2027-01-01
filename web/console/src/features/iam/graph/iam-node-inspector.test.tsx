import { type ApiClients, PrincipalType } from "@minerva/api-client";
import { initializeI18n } from "@minerva/i18n";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import type { GraphNode, ResolvedRoleBinding } from "./graph-model";
import { IamNodeInspector } from "./iam-node-inspector";

initializeI18n();

function createMockApiClients(): ApiClients {
  return {
    iamAdmin: {
      listRoles: vi.fn().mockResolvedValue({ roles: [{ roleId: "role-2", name: "editor" }] }),
      createRoleBinding: vi.fn().mockResolvedValue({ roleBindingId: "binding-2" }),
      deleteRoleBinding: vi.fn().mockResolvedValue({}),
      rotateServiceAccountKey: vi.fn().mockResolvedValue({ clientId: "client-1", clientSecret: "secret-1" }),
      deleteGroup: vi.fn().mockResolvedValue({}),
      deleteServiceAccount: vi.fn().mockResolvedValue({}),
    } as any,
    iamAuthz: {} as any,
    audit: {} as any,
    projectAdmin: {} as any,
  };
}

function userNode(): GraphNode {
  return {
    id: "user:user-1",
    type: "iamEntity",
    position: { x: 0, y: 0 },
    deletable: false,
    data: { kind: "user", entityId: "user-1", label: "user-1@example.com", roleNames: [], inheritedRoleNames: [] },
  };
}

function serviceAccountNode(): GraphNode {
  return {
    id: "service-account:sa-1",
    type: "iamEntity",
    position: { x: 0, y: 0 },
    deletable: true,
    data: { kind: "service-account", entityId: "sa-1", label: "ci-bot", roleNames: [], inheritedRoleNames: [] },
  };
}

function groupNode(): GraphNode {
  return {
    id: "group:group-1",
    type: "iamEntity",
    position: { x: 0, y: 0 },
    deletable: true,
    data: { kind: "group", entityId: "group-1", label: "platform-team", roleNames: [], inheritedRoleNames: [] },
  };
}

function renderInspector(props: {
  apiClients: ApiClients;
  node: GraphNode;
  roleBindings?: ResolvedRoleBinding[];
  inheritedRoles?: { roleName: string; fromGroupLabel: string }[];
  onClose?: () => void;
  onRoleBindingsChanged?: () => void;
  onEntityDeleted?: () => void;
}) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });

  return render(
    <QueryClientProvider client={queryClient}>
      <IamNodeInspector
        apiClients={props.apiClients}
        projectId="project-123"
        node={props.node}
        roleBindings={props.roleBindings ?? []}
        inheritedRoles={props.inheritedRoles ?? []}
        onClose={props.onClose ?? vi.fn()}
        onRoleBindingsChanged={props.onRoleBindingsChanged ?? vi.fn()}
        onEntityDeleted={props.onEntityDeleted ?? vi.fn()}
      />
    </QueryClientProvider>,
  );
}

describe("IamNodeInspector", () => {
  it("shows the selected node's kind and label", () => {
    renderInspector({ apiClients: createMockApiClients(), node: userNode() });

    expect(screen.getByText("user-1@example.com")).toBeTruthy();
    expect(screen.getByText("User")).toBeTruthy();
  });

  it("lists the roles currently bound to the node with a way to remove each", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();
    const onRoleBindingsChanged = vi.fn();

    renderInspector({
      apiClients,
      node: userNode(),
      roleBindings: [
        {
          roleBindingId: "binding-1",
          roleId: "role-1",
          roleName: "viewer",
          principal: { principalType: PrincipalType.USER, principalId: "user-1" },
        },
      ],
      onRoleBindingsChanged,
    });

    expect(screen.getByText("viewer")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: /remove viewer/i }));

    await waitFor(() => {
      expect(apiClients.iamAdmin.deleteRoleBinding).toHaveBeenCalledWith({ roleBindingId: "binding-1" });
    });
    expect(onRoleBindingsChanged).toHaveBeenCalled();
  });

  it("does not offer to remove a system-managed role", () => {
    renderInspector({
      apiClients: createMockApiClients(),
      node: userNode(),
      roleBindings: [
        {
          roleBindingId: "binding-1",
          roleId: "role-1",
          roleName: "notification-fanout",
          systemManaged: true,
          principal: { principalType: PrincipalType.USER, principalId: "user-1" },
        },
      ],
    });

    const button = screen.getByRole("button", { name: /remove notification-fanout/i }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
  });

  it("shows roles inherited from a parent group as read-only, distinct from the node's own roles", () => {
    renderInspector({
      apiClients: createMockApiClients(),
      node: userNode(),
      inheritedRoles: [{ roleName: "viewer", fromGroupLabel: "platform-team" }],
    });

    expect(screen.getByText("viewer")).toBeTruthy();
    expect(screen.getByText(/platform-team/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: /remove viewer/i })).toBeNull();
  });

  it("shows no inherited roles section content when the node has no group membership", () => {
    renderInspector({ apiClients: createMockApiClients(), node: userNode(), inheritedRoles: [] });

    expect(screen.getByText(/no inherited roles/i)).toBeTruthy();
  });

  it("assigns a role to the node via the role select and reports the change", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();
    const onRoleBindingsChanged = vi.fn();

    renderInspector({ apiClients, node: userNode(), onRoleBindingsChanged });

    await user.click(await screen.findByRole("combobox", { name: "Role" }));
    await user.click(await screen.findByRole("option", { name: "editor" }));
    await user.click(screen.getByRole("button", { name: /add role/i }));

    await waitFor(() => {
      expect(apiClients.iamAdmin.createRoleBinding).toHaveBeenCalledWith({
        projectId: "project-123",
        principal: { principalType: PrincipalType.USER, principalId: "user-1" },
        roleId: "role-2",
      });
    });
    expect(onRoleBindingsChanged).toHaveBeenCalled();
  });

  it("offers to rotate the key for a service account node and shows the new one-time secret", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();

    renderInspector({ apiClients, node: serviceAccountNode() });

    await user.click(screen.getByRole("button", { name: /rotate key/i }));

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("secret-1")).toBeTruthy();
    expect(apiClients.iamAdmin.rotateServiceAccountKey).toHaveBeenCalledWith({ serviceAccountId: "sa-1" });
  });

  it("does not offer key rotation for a user or group node", () => {
    renderInspector({ apiClients: createMockApiClients(), node: userNode() });
    expect(screen.queryByRole("button", { name: /rotate key/i })).toBeNull();

    renderInspector({ apiClients: createMockApiClients(), node: groupNode() });
    expect(screen.queryByRole("button", { name: /rotate key/i })).toBeNull();
  });

  it("deletes a group node after a confirmation step", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();
    const onEntityDeleted = vi.fn();

    renderInspector({ apiClients, node: groupNode(), onEntityDeleted });

    await user.click(screen.getByRole("button", { name: "Delete" }));
    const confirm = await screen.findByRole("alertdialog");
    await user.type(within(confirm).getByLabelText(/Type platform-team to confirm/), "platform-team");
    await user.click(within(confirm).getByRole("button", { name: "Delete" }));

    await waitFor(() => {
      expect(apiClients.iamAdmin.deleteGroup).toHaveBeenCalledWith({ groupId: "group-1" });
    });
    expect(onEntityDeleted).toHaveBeenCalled();
  });

  it("deletes a service account node after a confirmation step", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();
    const onEntityDeleted = vi.fn();

    renderInspector({ apiClients, node: serviceAccountNode(), onEntityDeleted });

    await user.click(screen.getByRole("button", { name: "Delete" }));
    const confirm = await screen.findByRole("alertdialog");
    await user.type(within(confirm).getByLabelText(/Type ci-bot to confirm/), "ci-bot");
    await user.click(within(confirm).getByRole("button", { name: "Delete" }));

    await waitFor(() => {
      expect(apiClients.iamAdmin.deleteServiceAccount).toHaveBeenCalledWith({ serviceAccountId: "sa-1" });
    });
    expect(onEntityDeleted).toHaveBeenCalled();
  });

  it("keeps the entity when the delete confirmation is cancelled", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();

    renderInspector({ apiClients, node: groupNode() });
    await user.click(screen.getByRole("button", { name: "Delete" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Cancel" }));

    expect(apiClients.iamAdmin.deleteGroup).not.toHaveBeenCalled();
  });

  it("does not offer a delete button for a user node, since there is no DeleteUser operation", () => {
    renderInspector({ apiClients: createMockApiClients(), node: userNode() });

    expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
  });

  it("calls onClose when the close button is clicked", async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();

    renderInspector({ apiClients: createMockApiClients(), node: userNode(), onClose });

    await user.click(screen.getByRole("button", { name: /close/i }));

    expect(onClose).toHaveBeenCalled();
  });
});
