import type { ApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { CurrentOrganizationProvider } from "../../lib/current-organization-context";
import { renderFeature } from "../../test/render-feature";
import { OrganizationMembers } from "./organization-members";

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    organizationAdmin: {
      listMembers: vi.fn().mockResolvedValue({ members: [] }),
      addMember: vi.fn(),
      removeMember: vi.fn(),
      ...overrides,
    },
  } as unknown as ApiClients;
}

function renderMembers(apiClients: ApiClients, route = "/") {
  return renderFeature(
    <CurrentOrganizationProvider organizationId="org-1">
      <OrganizationMembers apiClients={apiClients} />
    </CurrentOrganizationProvider>,
    { route },
  );
}

const OWNER = { organizationId: "org-1", principalId: "user-1", role: "owner" };

async function openAddDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "Add member" }));
  return screen.findByRole("dialog");
}

describe("OrganizationMembers", () => {
  it("fetches and renders members of the current organization", async () => {
    const apiClients = createMockApiClients({ listMembers: vi.fn().mockResolvedValue({ members: [OWNER] }) });

    renderMembers(apiClients);

    expect(await screen.findByText("user-1")).toBeTruthy();
    expect(screen.getByRole("cell", { name: "owner" })).toBeTruthy();
    expect(apiClients.organizationAdmin.listMembers).toHaveBeenCalledWith({ organizationId: "org-1" });
  });

  it("shows an empty state when there are no members", async () => {
    renderMembers(createMockApiClients());

    expect(await screen.findByText("No members for this organization")).toBeTruthy();
  });

  it("adds a member with the entered principal id and the default member role", async () => {
    const apiClients = createMockApiClients({
      addMember: vi.fn().mockResolvedValue({ organizationId: "org-1", principalId: "user-2", role: "member" }),
    });
    const user = userEvent.setup();
    renderMembers(apiClients);

    await screen.findByText("No members for this organization");
    const dialog = await openAddDialog(user);
    await user.type(within(dialog).getByLabelText("Principal ID"), "user-2");
    await user.click(within(dialog).getByRole("button", { name: "Add" }));

    await waitFor(() => {
      expect(apiClients.organizationAdmin.addMember).toHaveBeenCalledWith({
        organizationId: "org-1",
        principalId: "user-2",
        role: "member",
      });
    });
    expect(await screen.findByText("Member added")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(apiClients.organizationAdmin.listMembers).toHaveBeenCalledTimes(2);
  });

  it("adds an owner when the owner role is selected", async () => {
    const apiClients = createMockApiClients({
      addMember: vi.fn().mockResolvedValue({ organizationId: "org-1", principalId: "user-3", role: "owner" }),
    });
    const user = userEvent.setup();
    renderMembers(apiClients);

    await screen.findByText("No members for this organization");
    const dialog = await openAddDialog(user);
    await user.type(within(dialog).getByLabelText("Principal ID"), "user-3");
    await user.click(within(dialog).getByRole("combobox", { name: "Role" }));
    await user.click(await screen.findByRole("option", { name: "owner" }));
    await user.click(within(dialog).getByRole("button", { name: "Add" }));

    await waitFor(() => {
      expect(apiClients.organizationAdmin.addMember).toHaveBeenCalledWith({
        organizationId: "org-1",
        principalId: "user-3",
        role: "owner",
      });
    });
  });

  it("disables the add button while the principal id is empty", async () => {
    const user = userEvent.setup();
    renderMembers(createMockApiClients());

    await screen.findByText("No members for this organization");
    const dialog = await openAddDialog(user);

    expect((within(dialog).getByRole("button", { name: "Add" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("keeps the dialog open and shows the server error when adding fails", async () => {
    const apiClients = createMockApiClients({ addMember: vi.fn().mockRejectedValue(new Error("principal not found")) });
    const user = userEvent.setup();
    renderMembers(apiClients);

    await screen.findByText("No members for this organization");
    const dialog = await openAddDialog(user);
    await user.type(within(dialog).getByLabelText("Principal ID"), "ghost");
    await user.click(within(dialog).getByRole("button", { name: "Add" }));

    expect(await within(dialog).findByText("principal not found")).toBeTruthy();
  });

  it("asks for confirmation before removing a member, then removes it", async () => {
    const apiClients = createMockApiClients({
      listMembers: vi.fn().mockResolvedValue({ members: [OWNER] }),
      removeMember: vi.fn().mockResolvedValue({}),
    });
    const user = userEvent.setup();
    renderMembers(apiClients);

    await screen.findByText("user-1");
    await user.click(screen.getByRole("button", { name: "Remove" }));
    expect(apiClients.organizationAdmin.removeMember).not.toHaveBeenCalled();

    const confirm = await screen.findByRole("alertdialog");
    await user.click(within(confirm).getByRole("button", { name: "Remove" }));

    await waitFor(() => {
      expect(apiClients.organizationAdmin.removeMember).toHaveBeenCalledWith({
        organizationId: "org-1",
        principalId: "user-1",
      });
    });
    expect(await screen.findByText("Member removed")).toBeTruthy();
  });

  it("does not remove anything when the confirmation is cancelled", async () => {
    const apiClients = createMockApiClients({ listMembers: vi.fn().mockResolvedValue({ members: [OWNER] }) });
    const user = userEvent.setup();
    renderMembers(apiClients);

    await screen.findByText("user-1");
    await user.click(screen.getByRole("button", { name: "Remove" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Cancel" }));

    expect(apiClients.organizationAdmin.removeMember).not.toHaveBeenCalled();
  });

  it("shows an error toast when removing the last owner fails", async () => {
    const apiClients = createMockApiClients({
      listMembers: vi.fn().mockResolvedValue({ members: [OWNER] }),
      removeMember: vi.fn().mockRejectedValue(new Error("cannot remove the last owner")),
    });
    const user = userEvent.setup();
    renderMembers(apiClients);

    await screen.findByText("user-1");
    await user.click(screen.getByRole("button", { name: "Remove" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Remove" }));

    expect(await screen.findByText("cannot remove the last owner")).toBeTruthy();
  });

  it("filters members by the q query parameter", async () => {
    const apiClients = createMockApiClients({
      listMembers: vi.fn().mockResolvedValue({
        members: [OWNER, { organizationId: "org-1", principalId: "svc-build", role: "member" }],
      }),
    });

    renderMembers(apiClients, "/?q=svc");

    await screen.findByText("svc-build");
    expect(screen.queryByText("user-1")).toBeNull();
  });
});
