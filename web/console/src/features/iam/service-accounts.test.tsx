import { Code, ConnectError } from "@connectrpc/connect";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { createMockApiClients, PROJECT_ID, renderIam, SA_ID, SA_ROUTE, serviceAccount } from "./test-fixtures";

const withAccounts = (...accounts: unknown[]) =>
  createMockApiClients({ iamAdmin: { listServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: accounts }) } });

describe("ServiceAccountList", () => {
  it("lists the project's service accounts and links each to its page", async () => {
    const clients = withAccounts(serviceAccount());

    renderIam(clients);

    const link = await screen.findByRole("link", { name: "ci-bot" });
    expect(link.getAttribute("href")).toBe(SA_ROUTE);
    expect(clients.iamAdmin.listServiceAccounts).toHaveBeenCalledWith({ projectId: PROJECT_ID });
  });

  it("shows an empty state when there are none", async () => {
    renderIam(withAccounts());

    expect(await screen.findByText("No service accounts yet")).toBeTruthy();
  });

  it("shows a retryable error when the list fails to load", async () => {
    const clients = createMockApiClients({
      iamAdmin: { listServiceAccounts: vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable)) },
    });

    renderIam(clients);

    expect(await screen.findByText("Could not load service accounts")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("filters by name through the URL", async () => {
    const user = userEvent.setup();
    renderIam(withAccounts(serviceAccount(), serviceAccount({ serviceAccountId: "x", name: "deployer" })));
    await screen.findByText("deployer");

    await user.type(screen.getByRole("searchbox", { name: "Filter service accounts" }), "ci");

    expect(screen.queryByText("deployer")).toBeNull();
    expect(screen.getByTestId("location").textContent).toContain("q=ci");
  });

  it("creates an account and shows the one-time client secret in the dialog", async () => {
    const user = userEvent.setup();
    const clients = withAccounts();
    renderIam(clients);

    await user.click(await screen.findByRole("button", { name: "Create service account" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), " ci-bot ");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.iamAdmin.createServiceAccount).toHaveBeenCalledWith({ projectId: PROJECT_ID, name: "ci-bot" }),
    );
    const secretDialog = await screen.findByRole("dialog");
    expect(within(secretDialog).getByText(/will not be shown again/)).toBeTruthy();
    expect(within(secretDialog).getByText("cid")).toBeTruthy();
    expect(within(secretDialog).getByText("s3cret")).toBeTruthy();
  });

  it("keeps the dialog open and shows the server's reason when creation fails", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      iamAdmin: { createServiceAccount: vi.fn().mockRejectedValue(new ConnectError("name taken", Code.AlreadyExists)) },
    });
    renderIam(clients);

    await user.click(await screen.findByRole("button", { name: "Create service account" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "ci-bot");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByText(/name taken/)).toBeTruthy();
  });

  it("deletes an account only after its name is typed", async () => {
    const user = userEvent.setup();
    const clients = withAccounts(serviceAccount());
    renderIam(clients);

    await user.click(await screen.findByRole("button", { name: "Delete service account ci-bot" }));
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "Delete service account" });
    expect((confirm as HTMLButtonElement).disabled).toBe(true);
    await user.type(within(dialog).getByLabelText(/ci-bot/), "ci-bot");
    await user.click(confirm);

    await waitFor(() =>
      expect(clients.iamAdmin.deleteServiceAccount).toHaveBeenCalledWith({ serviceAccountId: SA_ID }),
    );
    expect(await screen.findByText("Service account deleted")).toBeTruthy();
  });
});
