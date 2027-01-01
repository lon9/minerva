import { Code, ConnectError } from "@connectrpc/connect";
import type { OperatorApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { TrustedSystemServicesList } from "./trusted-system-services-list";

const UNTRUSTED = { serviceAccountId: "sa-2", name: "audit-log-service" };
const TRUSTED = { serviceAccountId: "sa-1", name: "project-service" };

function mockApiClients(overrides: Record<string, unknown> = {}): OperatorApiClients {
  return {
    iamAdmin: {} as any,
    projectAdmin: {} as any,
    auditPlatform: {} as any,
    iamPlatformAdmin: {
      listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [] }),
      listTrustedSystemServices: vi.fn().mockResolvedValue({ trustedSystemServices: [] }),
      registerTrustedSystemService: vi.fn().mockResolvedValue({}),
      revokeTrustedSystemService: vi.fn().mockResolvedValue({}),
      rotateServiceAccountSecret: vi.fn(),
      createInternalServiceAccount: vi.fn(),
      seedIAMPermissions: vi.fn().mockResolvedValue({}),
      initializeServiceCatalog: vi.fn().mockResolvedValue({}),
      ...overrides,
    } as any,
  };
}

function trustedEntry(overrides: Record<string, unknown> = {}) {
  return { serviceAccountId: "sa-1", grantedBy: "operator-1", ...overrides };
}

function rowOf(name: string): HTMLElement {
  return screen.getAllByRole("row").find((row) => row.textContent?.includes(name))!;
}

describe("TrustedSystemServicesList", () => {
  it("lists internal service accounts joined with their trusted status", async () => {
    renderFeature(
      <TrustedSystemServicesList
        apiClients={mockApiClients({
          listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [TRUSTED, UNTRUSTED] }),
          listTrustedSystemServices: vi.fn().mockResolvedValue({ trustedSystemServices: [trustedEntry()] }),
        })}
      />,
    );

    await screen.findByText("project-service");
    expect(within(rowOf("project-service")).getByText("Trusted")).toBeTruthy();
    expect(within(rowOf("audit-log-service")).getByText("Not trusted")).toBeTruthy();
  });

  it("shows the registered service name, endpoint and group of a trusted account", async () => {
    renderFeature(
      <TrustedSystemServicesList
        apiClients={mockApiClients({
          listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [TRUSTED] }),
          listTrustedSystemServices: vi.fn().mockResolvedValue({
            trustedSystemServices: [
              trustedEntry({
                serviceName: "project",
                operatorEndpoint: "project.internal:9090",
                serviceGroup: "orchestrator",
              }),
            ],
          }),
        })}
      />,
    );

    await screen.findByText("project.internal:9090");
    const row = rowOf("project-service");
    expect(within(row).getByText("project")).toBeTruthy();
    expect(within(row).getByText("orchestrator")).toBeTruthy();
  });

  it("shows an empty state when there are no internal service accounts", async () => {
    renderFeature(<TrustedSystemServicesList apiClients={mockApiClients()} />);

    expect(await screen.findByText("No internal service accounts")).toBeTruthy();
  });

  it("shows a retryable error when the service accounts fail to load", async () => {
    const listInternalServiceAccounts = vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable));
    renderFeature(<TrustedSystemServicesList apiClients={mockApiClients({ listInternalServiceAccounts })} />);

    expect(await screen.findByText("Could not load trusted system services")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("filters through the URL", async () => {
    const user = userEvent.setup();
    renderFeature(
      <TrustedSystemServicesList
        apiClients={mockApiClients({
          listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [TRUSTED, UNTRUSTED] }),
        })}
      />,
    );
    await screen.findByText("audit-log-service");

    await user.type(screen.getByRole("searchbox", { name: "Filter service accounts" }), "audit");

    expect(screen.queryByText("project-service")).toBeNull();
    expect(screen.getByTestId("location").textContent).toContain("q=audit");
  });

  it("registers an untrusted account without optional fields", async () => {
    const clients = mockApiClients({
      listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [UNTRUSTED] }),
    });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Register audit-log-service" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Register" }));

    await waitFor(() =>
      expect(clients.iamPlatformAdmin.registerTrustedSystemService).toHaveBeenCalledWith({ serviceAccountId: "sa-2" }),
    );
    expect(await screen.findByText("Registered as a trusted system service")).toBeTruthy();
  });

  it("registers with service name, operator endpoint and service group when provided", async () => {
    const clients = mockApiClients({
      listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [UNTRUSTED] }),
    });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Register audit-log-service" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Service name"), "audit-log-service");
    await user.type(within(dialog).getByLabelText("Operator endpoint"), "audit-log-service.internal:9090");
    await user.type(within(dialog).getByLabelText("Service group"), "audit");
    await user.click(within(dialog).getByRole("button", { name: "Register" }));

    await waitFor(() =>
      expect(clients.iamPlatformAdmin.registerTrustedSystemService).toHaveBeenCalledWith({
        serviceAccountId: "sa-2",
        serviceName: "audit-log-service",
        operatorEndpoint: "audit-log-service.internal:9090",
        serviceGroup: "audit",
      }),
    );
  });

  it("keeps the register dialog open with the server's message when registering fails", async () => {
    const clients = mockApiClients({
      listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [UNTRUSTED] }),
      registerTrustedSystemService: vi.fn().mockRejectedValue(new Error("service name already taken")),
    });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Register audit-log-service" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Register" }));

    expect(await within(dialog).findByText("service name already taken")).toBeTruthy();
  });

  it("offers Revoke, not Register, for a trusted account", async () => {
    renderFeature(
      <TrustedSystemServicesList
        apiClients={mockApiClients({
          listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [TRUSTED] }),
          listTrustedSystemServices: vi.fn().mockResolvedValue({ trustedSystemServices: [trustedEntry()] }),
        })}
      />,
    );

    await screen.findByRole("button", { name: "Revoke project-service" });
    expect(screen.queryByRole("button", { name: "Register project-service" })).toBeNull();
  });

  it("revokes trust only after confirming", async () => {
    const clients = mockApiClients({
      listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [TRUSTED] }),
      listTrustedSystemServices: vi.fn().mockResolvedValue({ trustedSystemServices: [trustedEntry()] }),
    });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Revoke project-service" }));
    expect(clients.iamPlatformAdmin.revokeTrustedSystemService).not.toHaveBeenCalled();
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Revoke trust" }));

    await waitFor(() =>
      expect(clients.iamPlatformAdmin.revokeTrustedSystemService).toHaveBeenCalledWith({ serviceAccountId: "sa-1" }),
    );
    expect(await screen.findByText("Trust revoked")).toBeTruthy();
  });

  it("shows the server's message in a toast when revoking fails", async () => {
    const clients = mockApiClients({
      listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [TRUSTED] }),
      listTrustedSystemServices: vi.fn().mockResolvedValue({ trustedSystemServices: [trustedEntry()] }),
      revokeTrustedSystemService: vi.fn().mockRejectedValue(new Error("not an operator")),
    });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Revoke project-service" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Revoke trust" }));

    expect(await screen.findByText("not an operator")).toBeTruthy();
  });

  it("rotates a secret after confirming and shows the new secret once", async () => {
    const clients = mockApiClients({
      listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [TRUSTED] }),
      rotateServiceAccountSecret: vi
        .fn()
        .mockResolvedValue({ hydraClientId: "client-abc", clientSecret: "new-s3cr3t" }),
    });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Rotate secret for project-service" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Rotate secret" }));

    await waitFor(() =>
      expect(clients.iamPlatformAdmin.rotateServiceAccountSecret).toHaveBeenCalledWith({ serviceAccountId: "sa-1" }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("new-s3cr3t")).toBeTruthy();
    expect(within(dialog).getByText("client-abc")).toBeTruthy();

    await user.click(within(dialog).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByText("new-s3cr3t")).toBeNull());
  });

  it("shows the server's message in a toast when rotating fails", async () => {
    const clients = mockApiClients({
      listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [TRUSTED] }),
      rotateServiceAccountSecret: vi.fn().mockRejectedValue(new Error("not found")),
    });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Rotate secret for project-service" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Rotate secret" }));

    expect(await screen.findByText("not found")).toBeTruthy();
  });

  it("creates an internal service account and shows its one-time client secret", async () => {
    const clients = mockApiClients({
      createInternalServiceAccount: vi.fn().mockResolvedValue({
        serviceAccount: { serviceAccountId: "sa-9", name: "billing" },
        clientSecret: "s3cr3t-2",
        alreadyExisted: false,
        hydraClientId: "client-def",
      }),
    });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Create service account" }));
    const form = await screen.findByRole("dialog");
    const submit = within(form).getByRole("button", { name: "Create" }) as HTMLButtonElement;
    expect(submit.disabled).toBe(true);
    await user.type(within(form).getByLabelText("Name"), "billing");
    await user.click(submit);

    await waitFor(() =>
      expect(clients.iamPlatformAdmin.createInternalServiceAccount).toHaveBeenCalledWith({ name: "billing" }),
    );
    expect(await screen.findByText("s3cr3t-2")).toBeTruthy();
    expect(screen.getByText("client-def")).toBeTruthy();
  });

  it("does not show a secret when the service account already existed", async () => {
    const clients = mockApiClients({
      createInternalServiceAccount: vi.fn().mockResolvedValue({
        serviceAccount: { serviceAccountId: "sa-2", name: "audit-log-service" },
        clientSecret: "",
        alreadyExisted: true,
        hydraClientId: "client-def",
      }),
    });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Create service account" }));
    const form = await screen.findByRole("dialog");
    await user.type(within(form).getByLabelText("Name"), "audit-log-service");
    await user.click(within(form).getByRole("button", { name: "Create" }));

    expect(await screen.findByText("Already exists — the client secret was only shown at creation")).toBeTruthy();
    expect(screen.queryByText("Client credentials")).toBeNull();
  });

  it("keeps the create dialog open with the server's message when creating fails", async () => {
    const clients = mockApiClients({
      createInternalServiceAccount: vi.fn().mockRejectedValue(new Error("not an operator")),
    });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Create service account" }));
    const form = await screen.findByRole("dialog");
    await user.type(within(form).getByLabelText("Name"), "billing");
    await user.click(within(form).getByRole("button", { name: "Create" }));

    expect(await within(form).findByText("not an operator")).toBeTruthy();
  });

  it("initializes iam's own catalog via SeedIAMPermissions", async () => {
    const clients = mockApiClients();
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Initialize catalog for iam" }));

    await waitFor(() => expect(clients.iamPlatformAdmin.seedIAMPermissions).toHaveBeenCalledWith({}));
    expect(await screen.findByText("Catalog initialized: iam")).toBeTruthy();
  });

  it("initializes a trusted service's catalog from its row once it has a service name", async () => {
    const clients = mockApiClients({
      listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [TRUSTED] }),
      listTrustedSystemServices: vi.fn().mockResolvedValue({
        trustedSystemServices: [trustedEntry({ serviceName: "project-service" })],
      }),
    });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Initialize catalog for project-service" }));

    await waitFor(() =>
      expect(clients.iamPlatformAdmin.initializeServiceCatalog).toHaveBeenCalledWith({
        serviceName: "project-service",
      }),
    );
  });

  it("shows the server's message in a toast when catalog initialization fails", async () => {
    const clients = mockApiClients({ seedIAMPermissions: vi.fn().mockRejectedValue(new Error("seed failed")) });
    const user = userEvent.setup();
    renderFeature(<TrustedSystemServicesList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Initialize catalog for iam" }));

    expect(await screen.findByText("seed failed")).toBeTruthy();
  });

  it("does not offer catalog initialization for a trusted account with no service name", async () => {
    renderFeature(
      <TrustedSystemServicesList
        apiClients={mockApiClients({
          listInternalServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [TRUSTED] }),
          listTrustedSystemServices: vi.fn().mockResolvedValue({ trustedSystemServices: [trustedEntry()] }),
        })}
      />,
    );

    await screen.findByText("project-service");
    expect(within(rowOf("project-service")).queryByRole("button", { name: /Initialize catalog/ })).toBeNull();
  });
});
