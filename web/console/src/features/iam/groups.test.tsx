import { Code, ConnectError } from "@connectrpc/connect";
import { PrincipalType } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { createMockApiClients, GROUP_ID, GROUP_ROUTE, group, IAM_ROUTE, PROJECT_ID, renderIam } from "./test-fixtures";

const LIST_ROUTE = `${IAM_ROUTE}/groups`;

const withGroups = (...groups: unknown[]) =>
  createMockApiClients({ iamAdmin: { listGroups: vi.fn().mockResolvedValue({ groups }) } });

describe("GroupList", () => {
  it("lists the project's groups and links each to its page", async () => {
    const clients = withGroups(group());

    renderIam(clients, LIST_ROUTE);

    const link = await screen.findByRole("link", { name: "platform-team" });
    expect(link.getAttribute("href")).toBe(GROUP_ROUTE);
    expect(clients.iamAdmin.listGroups).toHaveBeenCalledWith({ projectId: PROJECT_ID });
  });

  it("shows an empty state when there are none", async () => {
    renderIam(withGroups(), LIST_ROUTE);

    expect(await screen.findByText("No groups yet")).toBeTruthy();
  });

  it("shows a retryable error when the list fails to load", async () => {
    const clients = createMockApiClients({
      iamAdmin: { listGroups: vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable)) },
    });

    renderIam(clients, LIST_ROUTE);

    expect(await screen.findByText("Could not load groups")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("filters by name through the URL", async () => {
    const user = userEvent.setup();
    renderIam(withGroups(group(), group({ groupId: "x", name: "billing" })), LIST_ROUTE);
    await screen.findByText("billing");

    await user.type(screen.getByRole("searchbox", { name: "Filter groups" }), "plat");

    expect(screen.queryByText("billing")).toBeNull();
    expect(screen.getByTestId("location").textContent).toContain("q=plat");
  });

  it("creates a group from the dialog with a trimmed name", async () => {
    const user = userEvent.setup();
    const clients = withGroups();
    renderIam(clients, LIST_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Create group" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), " platform-team ");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.iamAdmin.createGroup).toHaveBeenCalledWith({ projectId: PROJECT_ID, name: "platform-team" }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("keeps the dialog open and shows the server's reason when creation fails", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: { createGroup: vi.fn().mockRejectedValue(new ConnectError("name taken", Code.AlreadyExists)) },
    });
    renderIam(clients, LIST_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Create group" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "platform-team");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByText(/name taken/)).toBeTruthy();
  });

  it("shows a friendly message instead of the raw server error when permission is denied", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: {
        createGroup: vi
          .fn()
          .mockRejectedValue(new ConnectError("principal lacks iam.groups.create", Code.PermissionDenied)),
      },
    });
    renderIam(clients, LIST_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Create group" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "platform-team");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByText(/don't have permission/i)).toBeTruthy();
    expect(screen.queryByText(/principal lacks/i)).toBeNull();
  });

  it("deletes a group only after its name is typed", async () => {
    const user = userEvent.setup();
    const clients = withGroups(group());
    renderIam(clients, LIST_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Delete group platform-team" }));
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "Delete group" });
    expect((confirm as HTMLButtonElement).disabled).toBe(true);
    await user.type(within(dialog).getByLabelText(/platform-team/), "platform-team");
    await user.click(confirm);

    await waitFor(() => expect(clients.iamAdmin.deleteGroup).toHaveBeenCalledWith({ groupId: GROUP_ID }));
    expect(await screen.findByText("Group deleted")).toBeTruthy();
  });
});

describe("GroupDetail", () => {
  const member = (overrides: Record<string, unknown> = {}) => ({
    principalType: PrincipalType.USER,
    principalId: "user-1",
    ...overrides,
  });

  it("resolves the group from the id in the URL and lists its members", async () => {
    const clients = createMockApiClients({
      iamAdmin: { listGroupMembers: vi.fn().mockResolvedValue({ members: [member()] }) },
    });

    renderIam(clients, GROUP_ROUTE);

    expect(await screen.findByRole("heading", { name: "platform-team" })).toBeTruthy();
    expect(clients.iamAdmin.getGroup).toHaveBeenCalledWith({ groupId: GROUP_ID });
    expect(clients.iamAdmin.listGroupMembers).toHaveBeenCalledWith({ groupId: GROUP_ID });
    expect(await screen.findByText("user-1@example.com")).toBeTruthy();
  });

  it("redirects an old name to the canonical URL", async () => {
    renderIam(createMockApiClients(), `${IAM_ROUTE}/groups/old-name-${GROUP_ID}`);

    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(GROUP_ROUTE));
  });

  it("shows a not-found page for a malformed id and for a missing group", async () => {
    const { unmount } = renderIam(createMockApiClients(), `${IAM_ROUTE}/groups/nope`);
    expect(await screen.findByRole("heading", { name: /not found/i })).toBeTruthy();
    unmount();

    const clients = createMockApiClients({
      iamAdmin: { getGroup: vi.fn().mockRejectedValue(new ConnectError("x", Code.NotFound)) },
    });
    renderIam(clients, GROUP_ROUTE);
    expect(await screen.findByRole("heading", { name: /not found/i })).toBeTruthy();
  });

  it("shows an empty state when the group has no members", async () => {
    renderIam(createMockApiClients(), GROUP_ROUTE);

    expect(await screen.findByText("No members yet")).toBeTruthy();
  });

  it("adds an organization user as a member", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderIam(clients, GROUP_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Add member" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("combobox", { name: "Member" }));
    await user.click(await screen.findByRole("option", { name: "user-1@example.com" }));
    await user.click(within(dialog).getByRole("button", { name: "Add" }));

    await waitFor(() =>
      expect(clients.iamAdmin.addGroupMember).toHaveBeenCalledWith({
        groupId: GROUP_ID,
        member: { principalType: PrincipalType.USER, principalId: "user-1" },
      }),
    );
  });

  it("adds a user outside the organization by id", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderIam(clients, GROUP_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Add member" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("User ID (outside the organization)"), " outsider-9 ");
    await user.click(within(dialog).getByRole("button", { name: "Add" }));

    await waitFor(() =>
      expect(clients.iamAdmin.addGroupMember).toHaveBeenCalledWith({
        groupId: GROUP_ID,
        member: { principalType: PrincipalType.USER, principalId: "outsider-9" },
      }),
    );
  });

  it("keeps the dialog open and shows the reason when adding fails", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: { addGroupMember: vi.fn().mockRejectedValue(new ConnectError("already a member", Code.AlreadyExists)) },
    });
    renderIam(clients, GROUP_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Add member" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("User ID (outside the organization)"), "outsider-9");
    await user.click(within(dialog).getByRole("button", { name: "Add" }));

    expect(await within(dialog).findByText(/already a member/)).toBeTruthy();
  });

  it("removes a member after confirmation", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: { listGroupMembers: vi.fn().mockResolvedValue({ members: [member()] }) },
    });
    renderIam(clients, GROUP_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Remove user-1@example.com" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Remove member" }));

    await waitFor(() =>
      expect(clients.iamAdmin.removeGroupMember).toHaveBeenCalledWith({
        groupId: GROUP_ID,
        member: { principalType: PrincipalType.USER, principalId: "user-1" },
      }),
    );
    expect(await screen.findByText("Member removed")).toBeTruthy();
  });

  it("deletes the group from the detail page after typing its name, then returns to the list", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderIam(clients, GROUP_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Delete group" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByLabelText(/platform-team/), "platform-team");
    await user.click(within(dialog).getByRole("button", { name: "Delete group" }));

    await waitFor(() => expect(clients.iamAdmin.deleteGroup).toHaveBeenCalledWith({ groupId: GROUP_ID }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(LIST_ROUTE));
  });
});
