import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, ResourcePhase } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { CustomDomains, type DomainTarget } from "./custom-domains";

const domain = (overrides: Record<string, unknown> = {}) => ({
  customDomainId: "dom-1",
  hostname: "www.example.com",
  status: { phase: ResourcePhase.IN_PROGRESS, reason: "PendingDNS", message: "" },
  dnsRecords: [
    { type: "TXT", name: "_minerva-challenge.www.example.com", value: "minerva-verification=abc" },
    { type: "CNAME", name: "www.example.com", value: "apps.minerva.example" },
  ],
  lastCheck: { txtOk: true, targetOk: false, caaWarning: false, checkTime: { seconds: 1_700_000_000n, nanos: 0 } },
  ...overrides,
});

function createMockApiClients(routing: Record<string, unknown> = {}): ApiClients {
  return {
    routing: {
      // The server leaves DNS records out of the list; only Get returns them.
      listCustomDomains: vi.fn().mockResolvedValue({ customDomains: [domain({ dnsRecords: [] })] }),
      getCustomDomain: vi.fn().mockResolvedValue(domain()),
      getLimits: vi.fn().mockResolvedValue({ limits: [{ resource: "custom_domains", limit: 20, used: 4 }] }),
      createCustomDomain: vi.fn().mockResolvedValue(domain()),
      verifyCustomDomain: vi.fn().mockResolvedValue(domain()),
      deleteCustomDomain: vi
        .fn()
        .mockResolvedValue(domain({ status: { phase: ResourcePhase.DELETING, reason: "Deleting", message: "" } })),
      ...routing,
    } as any,
  } as unknown as ApiClients;
}

function renderPanel(apiClients: ApiClients, target: DomainTarget = { kind: "application", id: "app-1" }) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <CustomDomains apiClients={apiClients} projectId="project-1" environmentId="env-1" target={target} />
    </QueryClientProvider>,
  );
}

describe("CustomDomains", () => {
  it("shows how many custom domains the project has against its limit", async () => {
    const getLimits = vi.fn().mockResolvedValue({ limits: [{ resource: "custom_domains", limit: 20, used: 4 }] });

    renderPanel(createMockApiClients({ getLimits }));

    expect(await screen.findByText("Custom domains in this project: 4 / 20")).toBeTruthy();
    expect(getLimits.mock.calls[0][0]).toMatchObject({ projectId: "project-1" });
  });

  it("still renders the domains when the limit cannot be read", async () => {
    renderPanel(createMockApiClients({ getLimits: vi.fn().mockRejectedValue(new Error("denied")) }));

    expect((await screen.findAllByText("www.example.com")).length).toBeGreaterThan(0);
    expect(screen.queryByText(/Custom domains in this project/)).toBeNull();
  });

  it("lists the application's domains with their state and the DNS records to publish", async () => {
    const listCustomDomains = vi.fn().mockResolvedValue({ customDomains: [domain({ dnsRecords: [] })] });
    const getCustomDomain = vi.fn().mockResolvedValue(domain());

    renderPanel(createMockApiClients({ listCustomDomains, getCustomDomain }));

    expect((await screen.findAllByText("www.example.com")).length).toBeGreaterThan(0);
    expect(screen.getByText("Waiting for DNS")).toBeTruthy();
    expect(await screen.findByText("minerva-verification=abc")).toBeTruthy();
    expect(getCustomDomain.mock.calls[0][0]).toMatchObject({ projectId: "project-1", customDomainId: "dom-1" });
    expect(screen.getByText("apps.minerva.example")).toBeTruthy();
    expect(listCustomDomains.mock.calls[0][0]).toMatchObject({
      projectId: "project-1",
      environmentId: "env-1",
      applicationId: "app-1",
    });
  });

  it("shows the failure reason instead of an empty DNS record table when provisioning failed", async () => {
    const failed = domain({
      status: { phase: ResourcePhase.FAILED, reason: "Failed", message: "certificate issuance timed out" },
      dnsRecords: [],
    });

    renderPanel(createMockApiClients({ listCustomDomains: vi.fn().mockResolvedValue({ customDomains: [failed] }) }));

    expect(await screen.findByText("certificate issuance timed out")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("shows which record the last DNS check could not confirm", async () => {
    renderPanel(createMockApiClients());

    const txt = await screen.findByText(/ownership record \(TXT\)/i);
    expect(txt.textContent).toMatch(/ok/i);
    expect(screen.getByText(/routing record/i).textContent).toMatch(/not found/i);
  });

  it("warns when the CAA record blocks the platform's certificate issuer", async () => {
    const withCaa = domain({ lastCheck: { txtOk: true, targetOk: true, caaWarning: true } });
    renderPanel(createMockApiClients({ listCustomDomains: vi.fn().mockResolvedValue({ customDomains: [withCaa] }) }));

    expect(await screen.findByText(/CAA/)).toBeTruthy();
  });

  it("shows an empty state when the application has no domains", async () => {
    renderPanel(createMockApiClients({ listCustomDomains: vi.fn().mockResolvedValue({ customDomains: [] }) }));

    expect(await screen.findByText(/no custom domains/i)).toBeTruthy();
  });

  it("claims a hostname for the application", async () => {
    const user = userEvent.setup();
    const createCustomDomain = vi.fn().mockResolvedValue(domain());
    renderPanel(createMockApiClients({ createCustomDomain }));

    await user.type(await screen.findByLabelText(/hostname/i), "shop.example.com");
    await user.click(screen.getByRole("button", { name: /add domain/i }));

    await waitFor(() => expect(createCustomDomain).toHaveBeenCalled());
    expect(createCustomDomain.mock.calls[0][0]).toMatchObject({
      projectId: "project-1",
      environmentId: "env-1",
      target: { case: "applicationId", value: "app-1" },
      hostname: "shop.example.com",
    });
  });

  it("lists and claims domains for a function through the function_id fields", async () => {
    const user = userEvent.setup();
    const listCustomDomains = vi.fn().mockResolvedValue({ customDomains: [] });
    const createCustomDomain = vi.fn().mockResolvedValue(domain());
    renderPanel(createMockApiClients({ listCustomDomains, createCustomDomain }), { kind: "function", id: "fn-1" });

    await user.type(await screen.findByLabelText(/hostname/i), "api.example.com");
    await user.click(screen.getByRole("button", { name: /add domain/i }));

    await waitFor(() => expect(createCustomDomain).toHaveBeenCalled());
    expect(listCustomDomains.mock.calls[0][0]).toMatchObject({
      projectId: "project-1",
      environmentId: "env-1",
      functionId: "fn-1",
    });
    expect(listCustomDomains.mock.calls[0][0]).not.toHaveProperty("applicationId");
    expect(createCustomDomain.mock.calls[0][0]).toMatchObject({
      target: { case: "functionId", value: "fn-1" },
      hostname: "api.example.com",
    });
  });

  it("surfaces the server's rejection of a reserved hostname", async () => {
    const user = userEvent.setup();
    const createCustomDomain = vi
      .fn()
      .mockRejectedValue(new ConnectError("hostname is reserved", Code.InvalidArgument));
    renderPanel(createMockApiClients({ createCustomDomain }));

    await user.type(await screen.findByLabelText(/hostname/i), "api.minerva.example");
    await user.click(screen.getByRole("button", { name: /add domain/i }));

    expect(await screen.findByText(/hostname is reserved/i)).toBeTruthy();
  });

  it("re-checks DNS immediately on request", async () => {
    const user = userEvent.setup();
    const verifyCustomDomain = vi.fn().mockResolvedValue(domain());
    renderPanel(createMockApiClients({ verifyCustomDomain }));

    await user.click(await screen.findByRole("button", { name: /check dns now/i }));

    await waitFor(() => expect(verifyCustomDomain).toHaveBeenCalled());
    expect(verifyCustomDomain.mock.calls[0][0]).toMatchObject({ projectId: "project-1", customDomainId: "dom-1" });
  });

  it("does not offer a DNS re-check for a domain that is already being deleted", async () => {
    const deleting = domain({ status: { phase: ResourcePhase.DELETING, reason: "Deleting", message: "" } });
    renderPanel(createMockApiClients({ listCustomDomains: vi.fn().mockResolvedValue({ customDomains: [deleting] }) }));

    await screen.findAllByText("www.example.com");
    expect(screen.queryByRole("button", { name: /check dns now/i })).toBeNull();
  });

  it("requires typing the hostname before deleting a domain", async () => {
    const user = userEvent.setup();
    const deleteCustomDomain = vi
      .fn()
      .mockResolvedValue(domain({ status: { phase: ResourcePhase.DELETING, reason: "Deleting", message: "" } }));
    renderPanel(createMockApiClients({ deleteCustomDomain }));

    await user.click(await screen.findByRole("button", { name: /^delete$/i }));
    const confirm = screen.getByRole("button", { name: /confirm delete/i }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);

    await user.type(screen.getByLabelText(/type the hostname/i), "www.example.com");
    expect(confirm.disabled).toBe(false);
    await user.click(confirm);

    await waitFor(() => expect(deleteCustomDomain).toHaveBeenCalled());
    expect(deleteCustomDomain.mock.calls[0][0]).toMatchObject({ projectId: "project-1", customDomainId: "dom-1" });
  });

  it("copies a DNS record value to the clipboard", async () => {
    const user = userEvent.setup();
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    renderPanel(createMockApiClients());

    const row = (await screen.findByText("minerva-verification=abc")).closest("tr") as HTMLElement;
    await user.click(within(row).getByRole("button", { name: /copy/i }));

    expect(writeText).toHaveBeenCalledWith("minerva-verification=abc");
  });
});
