import { Code, ConnectError } from "@connectrpc/connect";
import type { ApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { OrganizationList } from "./organization-list";

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    organizationAdmin: {
      listOrganizations: vi.fn().mockResolvedValue({ organizations: [] }),
      createOrganization: vi.fn(),
      ...overrides,
    },
  } as unknown as ApiClients;
}

const ORG_ID = "11111111-1111-4111-8111-111111111111";

async function openCreateDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getAllByRole("button", { name: "Create organization" })[0]);
  return screen.findByRole("dialog");
}

describe("OrganizationList", () => {
  it("renders the organizations returned by the server", async () => {
    const apiClients = createMockApiClients({
      listOrganizations: vi.fn().mockResolvedValue({ organizations: [{ organizationId: "org-1", name: "acme" }] }),
    });

    renderFeature(<OrganizationList apiClients={apiClients} />);

    expect(await screen.findByText("acme")).toBeTruthy();
    expect(apiClients.organizationAdmin.listOrganizations).toHaveBeenCalledWith({});
  });

  it("shows an empty state when there are no organizations", async () => {
    renderFeature(<OrganizationList apiClients={createMockApiClients()} />);

    expect(await screen.findByText("No organizations yet")).toBeTruthy();
    // The header's button and the one in the empty state.
    expect(screen.getAllByRole("button", { name: "Create organization" })).toHaveLength(2);
  });

  it("links an organization to its overview, named for readability", async () => {
    const apiClients = createMockApiClients({
      listOrganizations: vi.fn().mockResolvedValue({ organizations: [{ organizationId: ORG_ID, name: "acme" }] }),
    });

    renderFeature(<OrganizationList apiClients={apiClients} />);

    await screen.findByText("acme");
    expect(screen.getByRole("link", { name: "acme" }).getAttribute("href")).toBe(`/o/acme-${ORG_ID}`);
  });

  it("creates an organization with the entered name and confirms with a toast", async () => {
    const apiClients = createMockApiClients({
      createOrganization: vi.fn().mockResolvedValue({ organizationId: "org-1", name: "new-org" }),
    });
    const user = userEvent.setup();
    renderFeature(<OrganizationList apiClients={apiClients} />);

    await screen.findByText("No organizations yet");
    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Organization name"), "new-org");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() => {
      expect(apiClients.organizationAdmin.createOrganization).toHaveBeenCalledWith({ name: "new-org" });
    });
    expect(await screen.findByText("Organization created")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(apiClients.organizationAdmin.listOrganizations).toHaveBeenCalledTimes(2);
  });

  it("disables the create button while the name is empty", async () => {
    const user = userEvent.setup();
    renderFeature(<OrganizationList apiClients={createMockApiClients()} />);

    await screen.findByText("No organizations yet");
    const dialog = await openCreateDialog(user);

    expect((within(dialog).getByRole("button", { name: "Create" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("shows a friendly message in the dialog instead of the raw server error when permission is denied", async () => {
    const apiClients = createMockApiClients({
      createOrganization: vi
        .fn()
        .mockRejectedValue(new ConnectError("principal lacks organization.create", Code.PermissionDenied)),
    });
    const user = userEvent.setup();
    renderFeature(<OrganizationList apiClients={apiClients} />);

    await screen.findByText("No organizations yet");
    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Organization name"), "dup-org");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByText(/don't have permission/i)).toBeTruthy();
    // A failed submit is about the whole form, not the name field.
    expect(dialog.querySelector('[aria-invalid="true"]')).toBeNull();
    expect(screen.queryByText(/principal lacks/i)).toBeNull();
    expect(screen.getByRole("dialog")).toBeTruthy();
  });

  it("filters rows by the q query parameter and writes typing back to the URL", async () => {
    const apiClients = createMockApiClients({
      listOrganizations: vi.fn().mockResolvedValue({
        organizations: [
          { organizationId: "org-1", name: "acme" },
          { organizationId: "org-2", name: "globex" },
        ],
      }),
    });
    const user = userEvent.setup();
    renderFeature(<OrganizationList apiClients={apiClients} />, { route: "/o?q=glo" });

    await screen.findByText("globex");
    expect(screen.queryByText("acme")).toBeNull();

    const filter = screen.getByRole("searchbox", { name: "Filter organizations" });
    await user.clear(filter);
    await user.type(filter, "acm");

    expect(await screen.findByText("acme")).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toBe("/o?q=acm");
  });

  it("shows a retryable error when the list cannot be loaded", async () => {
    const listOrganizations = vi
      .fn()
      .mockRejectedValueOnce(new ConnectError("boom", Code.Unavailable))
      .mockResolvedValue({ organizations: [{ organizationId: "org-1", name: "acme" }] });
    const user = userEvent.setup();
    renderFeature(<OrganizationList apiClients={createMockApiClients({ listOrganizations })} />);

    expect(await screen.findByText("Could not load organizations")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByText("acme")).toBeTruthy();
  });
});
