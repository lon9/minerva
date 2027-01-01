import { type ApiClients, PrincipalType } from "@minerva/api-client";
import { initializeI18n } from "@minerva/i18n";
import { ToastProvider } from "@minerva/ui";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentOrganizationProvider } from "../../../lib/current-organization-context";
import { CurrentProjectProvider } from "../../../lib/current-project-context";
import { computeAutoArrangePositions } from "./graph-layout";
import { IamGraph } from "./iam-graph";

initializeI18n();

function transformToPosition(transform: string): { x: number; y: number } {
  // jsdom 31+ serialises a zero y offset by dropping it ("translate(336px)"),
  // as the CSS spec allows, so y is optional and defaults to 0.
  const match = transform.match(/translate\(([-\d.]+)px(?:,\s*([-\d.]+)px)?\)/);
  return { x: Number(match?.[1]), y: Number(match?.[2] ?? 0) };
}

class ResizeObserverStub {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}
// @xyflow/react measures node/pane dimensions via ResizeObserver, which jsdom
// does not implement.
(globalThis as any).ResizeObserver = ResizeObserverStub;

function createMockApiClients(): ApiClients {
  return {
    iamAdmin: {
      listUsers: vi.fn().mockResolvedValue({ users: [{ userId: "user-1", email: "user-1@example.com" }] }),
      listServiceAccounts: vi
        .fn()
        .mockResolvedValue({ serviceAccounts: [{ serviceAccountId: "sa-1", name: "ci-bot" }] }),
      listGroups: vi.fn().mockResolvedValue({ groups: [{ groupId: "group-1", name: "platform-team" }] }),
      listGroupMembers: vi.fn().mockResolvedValue({ members: [] }),
      listRoles: vi
        .fn()
        .mockResolvedValue({ roles: [{ roleId: "role-1", name: "viewer", type: 3, permissionKeys: [] }] }),
      listRoleBindings: vi.fn().mockResolvedValue({ roleBindings: [] }),
      createGroup: vi.fn(),
      createServiceAccount: vi.fn(),
    } as any,
    iamAuthz: {} as any,
    audit: {} as any,
    projectAdmin: {} as any,
  };
}

function renderWithProviders(apiClients: ApiClients, organizationId = "org-1", projectId = "project-123") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });

  return render(
    <MemoryRouter initialEntries={["/iam/graph"]}>
      <QueryClientProvider client={queryClient}>
        <CurrentOrganizationProvider organizationId={organizationId}>
          <CurrentProjectProvider projectId={projectId}>
            <ToastProvider closeLabel="Close notification">
              <IamGraph apiClients={apiClients} />
            </ToastProvider>
          </CurrentProjectProvider>
        </CurrentOrganizationProvider>
      </QueryClientProvider>
    </MemoryRouter>,
  );
}

function renderWithSelectedProject(apiClients: ApiClients) {
  return renderWithProviders(apiClients);
}

describe("IamGraph", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("renders one node per user, service account, and group once a project is selected", async () => {
    renderWithSelectedProject(createMockApiClients());

    expect(await screen.findByText("user-1@example.com")).toBeTruthy();
    expect(await screen.findByText("ci-bot")).toBeTruthy();
    expect(await screen.findByText("platform-team")).toBeTruthy();
  });

  it("lists the users of the selected organization only", async () => {
    const apiClients = createMockApiClients();

    renderWithSelectedProject(apiClients);

    await screen.findByText("user-1@example.com");
    expect(apiClients.iamAdmin.listUsers).toHaveBeenCalledWith({ organizationId: "org-1", pageSize: 200 });
  });

  it("draws a user outside the organization that has a role binding, by shortened id", async () => {
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.listRoleBindings = vi.fn().mockResolvedValue({
      roleBindings: [
        {
          roleBindingId: "binding-9",
          roleId: "role-1",
          principal: { principalType: PrincipalType.USER, principalId: "aa78bd72-7807-4ab5-944c-f277886a19f1" },
        },
      ],
    });

    renderWithSelectedProject(apiClients);

    expect(await screen.findByText("aa78bd72…")).toBeTruthy();
    expect(await screen.findByText("viewer")).toBeTruthy();
  });

  it("draws a user outside the organization that is a member of a group", async () => {
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.listGroupMembers = vi.fn().mockResolvedValue({
      members: [{ principalType: PrincipalType.USER, principalId: "bb11cc22-0000-0000-0000-000000000000" }],
    });

    renderWithSelectedProject(apiClients);

    expect(await screen.findByText("bb11cc22…")).toBeTruthy();
  });

  it("does not draw users when no organization is selected, but still draws the project's principals", async () => {
    const apiClients = createMockApiClients();

    renderWithProviders(apiClients, "");

    expect(await screen.findByText("ci-bot")).toBeTruthy();
    expect(apiClients.iamAdmin.listUsers).not.toHaveBeenCalled();
    expect(screen.queryByText("user-1@example.com")).toBeNull();
  });

  it("does not render a role as a node in this graph, since roles are configured on their own pages", async () => {
    renderWithSelectedProject(createMockApiClients());

    await screen.findByText("platform-team");

    expect(screen.queryByText("viewer")).toBeNull();
  });

  it("shows the roles bound to an entity next to its node", async () => {
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.listRoleBindings = vi.fn().mockResolvedValue({
      roleBindings: [
        {
          roleBindingId: "binding-1",
          roleId: "role-1",
          principal: { principalType: PrincipalType.USER, principalId: "user-1" },
        },
      ],
    });

    renderWithSelectedProject(apiClients);

    expect(await screen.findByText("viewer")).toBeTruthy();
  });

  it("shows no bound roles for an entity with no role bindings", async () => {
    renderWithSelectedProject(createMockApiClients());

    expect(await screen.findAllByText(/no roles/i)).not.toEqual([]);
  });

  it("shows a role bound to a group on the node of a user who is a member of that group, since it is inherited", async () => {
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.listGroupMembers = vi
      .fn()
      .mockResolvedValue({ members: [{ principalType: PrincipalType.USER, principalId: "user-1" }] });
    apiClients.iamAdmin.listRoleBindings = vi.fn().mockResolvedValue({
      roleBindings: [
        {
          roleBindingId: "binding-1",
          roleId: "role-1",
          principal: { principalType: PrincipalType.GROUP, principalId: "group-1" },
        },
      ],
    });

    renderWithSelectedProject(apiClients);
    await screen.findByText("platform-team");
    await screen.findByText("user-1@example.com");

    // "viewer" renders once directly on the group's own node, and again as
    // an inherited badge on the member's node.
    await waitFor(() => {
      const viewerElements = screen.queryAllByText("viewer");
      expect(viewerElements.length).toBeGreaterThanOrEqual(2);
    });
  });

  it("never links out to another page to manage roles, since everything must complete on the graph", async () => {
    renderWithSelectedProject(createMockApiClients());
    await screen.findByText("platform-team");

    expect(screen.queryByRole("link", { name: /roles/i })).toBeNull();
    expect(screen.queryByRole("link", { name: /role bindings/i })).toBeNull();
  });

  it("does not show the role creation form until Manage Roles is opened", async () => {
    renderWithSelectedProject(createMockApiClients());
    await screen.findByText("platform-team");

    expect(screen.queryByRole("button", { name: "Create custom role" })).toBeNull();
  });

  it("opens role creation and permission editing in-canvas via the Manage Roles dialog", async () => {
    const user = userEvent.setup();
    renderWithSelectedProject(createMockApiClients());
    await screen.findByText("platform-team");

    await user.click(screen.getByRole("button", { name: /manage roles/i }));

    await user.click(await screen.findByRole("button", { name: "Create custom role" }));

    expect(await screen.findByLabelText("Role name")).toBeTruthy();
    expect(screen.getByLabelText("Search permissions")).toBeTruthy();
  });

  it("opens the node inspector for a clicked node and shows its bound roles", async () => {
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.listRoleBindings = vi.fn().mockResolvedValue({
      roleBindings: [
        {
          roleBindingId: "binding-1",
          roleId: "role-1",
          principal: { principalType: PrincipalType.USER, principalId: "user-1" },
        },
      ],
    });

    renderWithSelectedProject(apiClients);
    const userNodeLabel = await screen.findByText("user-1@example.com");

    // fireEvent.click dispatches only a "click" event, unlike user.click's
    // full pointerdown/mousedown/mouseup sequence, which would also arm
    // @xyflow/react's d3-drag node-drag handler — that handler reads
    // event.view.document and jsdom's synthetic mousedown leaves view null.
    fireEvent.click(userNodeLabel);

    const inspector = await screen.findByText("Close");
    expect(inspector).toBeTruthy();
    expect(screen.getByRole("button", { name: /remove viewer/i })).toBeTruthy();
  });

  it("rotates a service account's key from its node inspector without navigating away", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.rotateServiceAccountKey = vi
      .fn()
      .mockResolvedValue({ clientId: "client-new", clientSecret: "secret-new" });

    renderWithSelectedProject(apiClients);
    fireEvent.click(await screen.findByText("ci-bot"));
    await user.click(screen.getByRole("button", { name: /rotate key/i }));

    expect(await screen.findByText(/secret-new/)).toBeTruthy();
    expect(apiClients.iamAdmin.rotateServiceAccountKey).toHaveBeenCalledWith({ serviceAccountId: "sa-1" });
  });

  it("deletes a group from its node inspector after confirming, without navigating away", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.deleteGroup = vi.fn().mockResolvedValue({});

    renderWithSelectedProject(apiClients);
    fireEvent.click(await screen.findByText("platform-team"));
    await user.click(screen.getByRole("button", { name: "Delete" }));
    const confirm = await screen.findByRole("alertdialog");
    await user.type(within(confirm).getByLabelText(/Type platform-team to confirm/), "platform-team");
    await user.click(within(confirm).getByRole("button", { name: "Delete" }));

    await waitFor(() => {
      expect(apiClients.iamAdmin.deleteGroup).toHaveBeenCalledWith({ groupId: "group-1" });
    });
  });

  it("does not warn about an unregistered React Flow node or edge type", async () => {
    // React Flow's "not found. Using fallback type" warning is gated on
    // NODE_ENV === "development" (the mode the reported browser error came
    // from), so it must be stubbed here since vitest normally runs as "test".
    vi.stubEnv("NODE_ENV", "development");
    const consoleWarnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.listGroupMembers = vi
      .fn()
      .mockResolvedValue({ members: [{ principalType: "USER", principalId: "user-1" }] });

    renderWithSelectedProject(apiClients);
    await screen.findByText("platform-team");

    const unregisteredTypeWarnings = consoleWarnSpy.mock.calls.filter((call) =>
      String(call[0]).includes("not found. Using fallback type"),
    );
    expect(unregisteredTypeWarnings).toEqual([]);

    consoleWarnSpy.mockRestore();
    vi.unstubAllEnvs();
  });

  it("creates a group from the toolbar form", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.createGroup = vi.fn().mockResolvedValue({ groupId: "group-2", name: "new-team" });

    renderWithSelectedProject(apiClients);
    await screen.findByText("platform-team");

    await user.type(screen.getByLabelText(/group name/i), "new-team");
    await user.click(screen.getByRole("button", { name: /add group/i }));

    await waitFor(() => {
      expect(apiClients.iamAdmin.createGroup).toHaveBeenCalledWith({
        projectId: "project-123",
        name: "new-team",
      });
    });
  });

  it("reports a failed group creation in a toast", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.createGroup = vi.fn().mockRejectedValue(new Error("name already taken"));

    renderWithSelectedProject(apiClients);
    await screen.findByText("platform-team");
    await user.type(screen.getByLabelText(/group name/i), "dup");
    await user.click(screen.getByRole("button", { name: /add group/i }));

    expect(await screen.findByText(/name already taken/)).toBeTruthy();
  });

  it("creates a service account from the toolbar form and shows the one-time secret", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.createServiceAccount = vi.fn().mockResolvedValue({
      serviceAccountId: "sa-2",
      clientId: "client-abc",
      clientSecret: "secret-xyz",
    });

    renderWithSelectedProject(apiClients);
    await screen.findByText("ci-bot");

    await user.type(screen.getByLabelText(/service account name/i), "new-bot");
    await user.click(screen.getByRole("button", { name: /add service account/i }));

    expect(await screen.findByText(/secret-xyz/)).toBeTruthy();
  });

  it("shows an error banner when creating a group fails", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.createGroup = vi.fn().mockRejectedValue(new Error("name already taken"));

    renderWithSelectedProject(apiClients);
    await screen.findByText("platform-team");

    await user.type(screen.getByLabelText(/group name/i), "platform-team");
    await user.click(screen.getByRole("button", { name: /add group/i }));

    expect(await screen.findByText(/name already taken/i)).toBeTruthy();
  });

  it("spreads unrelated nodes to distinct, non-overlapping positions when Auto Arrange is clicked", async () => {
    const user = userEvent.setup();
    renderWithSelectedProject(createMockApiClients());

    const userLabel = await screen.findByText("user-1@example.com");
    const serviceAccountLabel = await screen.findByText("ci-bot");
    const groupLabel = await screen.findByText("platform-team");
    const userNode = userLabel.closest(".react-flow__node") as HTMLElement;
    const serviceAccountNode = serviceAccountLabel.closest(".react-flow__node") as HTMLElement;
    const groupNode = groupLabel.closest(".react-flow__node") as HTMLElement;

    await user.click(screen.getByRole("button", { name: /auto arrange/i }));

    await waitFor(() => {
      const transforms = [userNode.style.transform, serviceAccountNode.style.transform, groupNode.style.transform];
      expect(new Set(transforms).size).toBe(3);
    });
  });

  it("auto-arranges the graph on its own once initial data has loaded, e.g. on a page reload, without requiring an Auto Arrange click", async () => {
    const user = userEvent.setup();
    renderWithSelectedProject(createMockApiClients());

    const userLabel = await screen.findByText("user-1@example.com");
    const serviceAccountLabel = await screen.findByText("ci-bot");
    const groupLabel = await screen.findByText("platform-team");
    const userNode = userLabel.closest(".react-flow__node") as HTMLElement;
    const serviceAccountNode = serviceAccountLabel.closest(".react-flow__node") as HTMLElement;
    const groupNode = groupLabel.closest(".react-flow__node") as HTMLElement;

    // The incremental layered placement used while queries are still
    // resolving spaces unrelated nodes 96px apart (one row height); the
    // grid-packed Auto Arrange layout spaces them 144px apart (a node's
    // height plus its component gap). Waiting for the wider spacing here
    // confirms the packed layout ran on its own, with no click.
    await waitFor(() => {
      const transforms = [userNode.style.transform, serviceAccountNode.style.transform, groupNode.style.transform];
      expect(new Set(transforms).size).toBe(3);
      expect(transforms.some((t) => t.includes("144"))).toBe(true);
    });
    const transformsBeforeClick = [
      userNode.style.transform,
      serviceAccountNode.style.transform,
      groupNode.style.transform,
    ];

    // Clicking Auto Arrange afterwards should be a no-op: the graph already
    // matches what that button would produce.
    await user.click(screen.getByRole("button", { name: /auto arrange/i }));

    await waitFor(() => {
      expect([userNode.style.transform, serviceAccountNode.style.transform, groupNode.style.transform]).toEqual(
        transformsBeforeClick,
      );
    });
  });

  it("still lays a member out beside its group in the final layout even when the membership query resolves after every other query has settled", async () => {
    // Regression: a group's member query is created dynamically once the
    // group itself is known, so it resolves strictly later than the other
    // five queries the graph waits on. If "all initial data loaded" were
    // declared true even one render before that membership query actually
    // settles, the final auto-arrange would run edge-blind — the group and
    // its member would each get treated as their own disconnected
    // component and parked in whatever column the packing grid assigns —
    // and the edge would render as an awkward loop between two nodes that
    // only coincidentally ended up sharing a column, never as a proper
    // parent-left/child-right pair. Delaying listGroupMembers reproduces
    // that ordering deterministically.
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.listGroupMembers = vi
      .fn()
      .mockImplementation(
        () =>
          new Promise((resolve) =>
            setTimeout(() => resolve({ members: [{ principalType: PrincipalType.USER, principalId: "user-1" }] }), 20),
          ),
      );

    renderWithSelectedProject(apiClients);

    const userNode = (await screen.findByText("user-1@example.com")).closest(".react-flow__node") as HTMLElement;
    const groupNode = (await screen.findByText("platform-team")).closest(".react-flow__node") as HTMLElement;

    // Ground truth: what the layout algorithm itself produces once it
    // actually knows about the membership edge (React Flow does not render
    // edge paths/labels in jsdom at all — there is no DOM signal to wait on
    // for "the edge is known" — so this recomputes independently instead).
    const expectedPositions = computeAutoArrangePositions(
      [{ id: "user:user-1" }, { id: "service-account:sa-1" }, { id: "group:group-1" }],
      [{ source: "group:group-1", target: "user:user-1" }],
    );

    await waitFor(() => {
      expect(transformToPosition(userNode.style.transform)).toEqual(expectedPositions.get("user:user-1"));
      expect(transformToPosition(groupNode.style.transform)).toEqual(expectedPositions.get("group:group-1"));
    });
  });

  it("renders already in the auto-arranged layout the very first moment a node appears, instead of flashing a plain layered placement first", async () => {
    renderWithSelectedProject(createMockApiClients());

    // Deliberately not wrapped in waitFor: this checks the transform at the
    // instant each node's text first lands in the DOM, so a transient
    // pre-arrangement layout (96px row spacing, before jumping to the
    // packed 144px spacing once loading finishes) would be caught here.
    const userNode = (await screen.findByText("user-1@example.com")).closest(".react-flow__node") as HTMLElement;
    const serviceAccountNode = (await screen.findByText("ci-bot")).closest(".react-flow__node") as HTMLElement;
    const groupNode = (await screen.findByText("platform-team")).closest(".react-flow__node") as HTMLElement;

    const transforms = [userNode.style.transform, serviceAccountNode.style.transform, groupNode.style.transform];
    expect(new Set(transforms).size).toBe(3);
    expect(transforms.some((t) => t.includes("144"))).toBe(true);
  });
});
