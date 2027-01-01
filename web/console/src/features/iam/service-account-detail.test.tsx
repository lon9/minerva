import { Code, ConnectError } from "@connectrpc/connect";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { createMockApiClients, IAM_ROUTE, PROJECT_ID, renderIam, SA_ID, SA_ROUTE } from "./test-fixtures";

const SUBJECT = "system:serviceaccount:env-env-1:app-1";

describe("ServiceAccountDetail", () => {
  it("resolves the account from the id in the URL", async () => {
    const clients = createMockApiClients();

    renderIam(clients, SA_ROUTE);

    expect(await screen.findByRole("heading", { name: "ci-bot" })).toBeTruthy();
    expect(clients.iamAdmin.getServiceAccount).toHaveBeenCalledWith({ serviceAccountId: SA_ID });
  });

  it("redirects an old name to the canonical URL", async () => {
    renderIam(createMockApiClients(), `${IAM_ROUTE}/service-accounts/old-name-${SA_ID}`);

    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(SA_ROUTE));
  });

  it("shows a not-found page for a malformed id and for a missing account", async () => {
    const { unmount } = renderIam(createMockApiClients(), `${IAM_ROUTE}/service-accounts/nope`);
    expect(await screen.findByRole("heading", { name: /not found/i })).toBeTruthy();
    unmount();

    const clients = createMockApiClients({
      iamAdmin: { getServiceAccount: vi.fn().mockRejectedValue(new ConnectError("x", Code.NotFound)) },
    });
    renderIam(clients, SA_ROUTE);
    expect(await screen.findByRole("heading", { name: /not found/i })).toBeTruthy();
  });

  it("rotates the key after confirmation and shows the new secret once", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderIam(clients, SA_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Rotate key" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Rotate key" }));

    await waitFor(() =>
      expect(clients.iamAdmin.rotateServiceAccountKey).toHaveBeenCalledWith({ serviceAccountId: SA_ID }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("new-s3cret")).toBeTruthy();
  });

  it("deletes the account from Settings after typing its name, then returns to the list", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderIam(clients, SA_ROUTE);

    await user.click(await screen.findByRole("button", { name: "Delete service account" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByLabelText(/ci-bot/), "ci-bot");
    await user.click(within(dialog).getByRole("button", { name: "Delete service account" }));

    await waitFor(() =>
      expect(clients.iamAdmin.deleteServiceAccount).toHaveBeenCalledWith({ serviceAccountId: SA_ID }),
    );
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`${IAM_ROUTE}/service-accounts`));
  });

  describe("Workload Identity", () => {
    it("lists the bindings of the account", async () => {
      const clients = createMockApiClients({
        iamAdmin: {
          listWorkloadIdentityBindings: vi
            .fn()
            .mockResolvedValue({ bindings: [{ workloadIdentityBindingId: "b-1", subject: SUBJECT }] }),
        },
      });

      renderIam(clients, SA_ROUTE);

      expect(await screen.findByText(SUBJECT)).toBeTruthy();
      expect(clients.iamAdmin.listWorkloadIdentityBindings).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        serviceAccountId: SA_ID,
      });
    });

    it("binds an application of the first environment", async () => {
      const user = userEvent.setup();
      const clients = createMockApiClients();
      renderIam(clients, SA_ROUTE);

      await user.click(await screen.findByRole("combobox", { name: "Application" }));
      await user.click(await screen.findByRole("option", { name: "web" }));
      await user.click(screen.getByRole("button", { name: "Bind" }));

      await waitFor(() =>
        expect(clients.iamAdmin.createWorkloadIdentityBinding).toHaveBeenCalledWith({
          projectId: PROJECT_ID,
          serviceAccountId: SA_ID,
          environmentId: "env-1",
          applicationId: "app-1",
        }),
      );
      expect(await screen.findByText("Workload bound")).toBeTruthy();
    });

    it("binds a function when the kind is switched", async () => {
      const user = userEvent.setup();
      const clients = createMockApiClients();
      renderIam(clients, SA_ROUTE);

      await user.click(await screen.findByRole("combobox", { name: "Workload kind" }));
      await user.click(await screen.findByRole("option", { name: "Function" }));
      await user.click(await screen.findByRole("combobox", { name: "Function" }));
      await user.click(await screen.findByRole("option", { name: "Resizer" }));
      await user.click(screen.getByRole("button", { name: "Bind" }));

      await waitFor(() =>
        expect(clients.iamAdmin.createWorkloadIdentityBinding).toHaveBeenCalledWith({
          projectId: PROJECT_ID,
          serviceAccountId: SA_ID,
          environmentId: "env-1",
          functionId: "fn-1",
        }),
      );
    });

    it("binds a job when the kind is switched", async () => {
      const user = userEvent.setup();
      const clients = createMockApiClients();
      renderIam(clients, SA_ROUTE);

      await user.click(await screen.findByRole("combobox", { name: "Workload kind" }));
      await user.click(await screen.findByRole("option", { name: "Job" }));
      await user.click(await screen.findByRole("combobox", { name: "Job" }));
      await user.click(await screen.findByRole("option", { name: "Nightly batch" }));
      await user.click(screen.getByRole("button", { name: "Bind" }));

      await waitFor(() =>
        expect(clients.iamAdmin.createWorkloadIdentityBinding).toHaveBeenCalledWith({
          projectId: PROJECT_ID,
          serviceAccountId: SA_ID,
          environmentId: "env-1",
          jobId: "job-1",
        }),
      );
    });

    it("unbinds after confirmation", async () => {
      const user = userEvent.setup();
      const clients = createMockApiClients({
        iamAdmin: {
          listWorkloadIdentityBindings: vi
            .fn()
            .mockResolvedValue({ bindings: [{ workloadIdentityBindingId: "b-1", subject: SUBJECT }] }),
        },
      });
      renderIam(clients, SA_ROUTE);

      await user.click(await screen.findByRole("button", { name: "Unbind" }));
      await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Unbind" }));

      await waitFor(() =>
        expect(clients.iamAdmin.deleteWorkloadIdentityBinding).toHaveBeenCalledWith({
          workloadIdentityBindingId: "b-1",
        }),
      );
    });

    it("shows the server's reason in a toast when binding fails", async () => {
      const user = userEvent.setup();
      const clients = createMockApiClients({
        iamAdmin: {
          createWorkloadIdentityBinding: vi
            .fn()
            .mockRejectedValue(new ConnectError("already bound", Code.AlreadyExists)),
        },
      });
      renderIam(clients, SA_ROUTE);

      await user.click(await screen.findByRole("combobox", { name: "Application" }));
      await user.click(await screen.findByRole("option", { name: "web" }));
      await user.click(screen.getByRole("button", { name: "Bind" }));

      expect(await screen.findByText(/already bound/)).toBeTruthy();
    });
  });
});
