import { Code, ConnectError } from "@connectrpc/connect";
import type { OperatorApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { IdentityProvidersList } from "./identity-providers-list";

const apiProvider = {
  identityProviderId: "corp-sso",
  type: "oidc",
  displayName: "Corp SSO",
  issuer: "https://sso.example.com",
  baseUrl: "",
  clientId: "client-1",
  scopes: ["openid", "email"],
  enabled: true,
  source: "api",
  etag: "v7",
};
const configProvider = {
  ...apiProvider,
  identityProviderId: "google",
  displayName: "Google",
  issuer: "https://accounts.google.com",
  source: "config",
};

function mockApiClients(overrides: Record<string, unknown> = {}): OperatorApiClients {
  return {
    iamAdmin: {} as any,
    projectAdmin: {} as any,
    iamPlatformAdmin: {
      listIdentityProviders: vi.fn().mockResolvedValue({ providers: [apiProvider, configProvider] }),
      createIdentityProvider: vi.fn().mockResolvedValue({}),
      updateIdentityProvider: vi.fn().mockResolvedValue({}),
      setIdentityProviderEnabled: vi.fn().mockResolvedValue({}),
      deleteIdentityProvider: vi.fn().mockResolvedValue({}),
      ...overrides,
    } as any,
    auditPlatform: {} as any,
  };
}

describe("IdentityProvidersList", () => {
  it("lists providers with type, source and enabled state, never a secret", async () => {
    renderFeature(<IdentityProvidersList apiClients={mockApiClients()} />);

    const row = (await screen.findByText("Corp SSO")).closest("tr")!;
    expect(within(row).getByText("oidc")).toBeTruthy();
    expect(within(row).getByText("api")).toBeTruthy();
    expect(within(row).getByText("Enabled")).toBeTruthy();
    expect(screen.queryByText(/secret/i, { selector: "td" })).toBeNull();
  });

  it("shows an empty state when there are no providers", async () => {
    renderFeature(
      <IdentityProvidersList
        apiClients={mockApiClients({ listIdentityProviders: vi.fn().mockResolvedValue({ providers: [] }) })}
      />,
    );

    expect(await screen.findByText("No identity providers")).toBeTruthy();
  });

  it("shows a retryable error when the list fails to load", async () => {
    const listIdentityProviders = vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable));
    renderFeature(<IdentityProvidersList apiClients={mockApiClients({ listIdentityProviders })} />);

    expect(await screen.findByText("Could not load identity providers")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("filters through the URL", async () => {
    const user = userEvent.setup();
    renderFeature(<IdentityProvidersList apiClients={mockApiClients()} />);
    await screen.findByText("Corp SSO");

    await user.type(screen.getByRole("searchbox", { name: "Filter identity providers" }), "google");

    expect(screen.queryByText("Corp SSO")).toBeNull();
    expect(screen.getByTestId("location").textContent).toContain("q=google");
  });

  it("creates an OIDC provider with the secret taken from a password field", async () => {
    const clients = mockApiClients();
    const user = userEvent.setup();
    renderFeature(<IdentityProvidersList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Add identity provider" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("ID"), "new-sso");
    await user.type(within(dialog).getByLabelText("Display name"), "New SSO");
    await user.type(within(dialog).getByLabelText("Issuer"), "https://new.example.com");
    await user.type(within(dialog).getByLabelText("Client ID"), "client-2");
    const secret = within(dialog).getByLabelText("Client secret") as HTMLInputElement;
    expect(secret.type).toBe("password");
    await user.type(secret, "s3cret");
    await user.type(within(dialog).getByLabelText("Scopes"), "openid email");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.iamPlatformAdmin.createIdentityProvider).toHaveBeenCalledWith({
        identityProviderId: "new-sso",
        type: "oidc",
        displayName: "New SSO",
        issuer: "https://new.example.com",
        baseUrl: "",
        clientId: "client-2",
        clientSecret: "s3cret",
        scopes: ["openid", "email"],
        enabled: true,
      }),
    );
    expect(await screen.findByText("Identity provider created")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("does not keep a typed secret after the dialog is closed", async () => {
    const user = userEvent.setup();
    renderFeature(<IdentityProvidersList apiClients={mockApiClients()} />);

    await user.click(await screen.findByRole("button", { name: "Add identity provider" }));
    await user.type(within(await screen.findByRole("dialog")).getByLabelText("Client secret"), "s3cret");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await user.click(screen.getByRole("button", { name: "Add identity provider" }));

    expect((within(await screen.findByRole("dialog")).getByLabelText("Client secret") as HTMLInputElement).value).toBe(
      "",
    );
  });

  it("sends base_url instead of issuer for GitHub", async () => {
    const clients = mockApiClients();
    const user = userEvent.setup();
    renderFeature(<IdentityProvidersList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Add identity provider" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("combobox", { name: "Type" }));
    await user.click(await screen.findByRole("option", { name: "github" }));
    expect(within(dialog).queryByLabelText("Issuer")).toBeNull();
    await user.type(within(dialog).getByLabelText("ID"), "github");
    await user.type(within(dialog).getByLabelText("Display name"), "GitHub");
    await user.type(within(dialog).getByLabelText("Base URL (GitHub Enterprise Server)"), "https://ghe.example.com");
    await user.type(within(dialog).getByLabelText("Client ID"), "gh");
    await user.type(within(dialog).getByLabelText("Client secret"), "s");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(clients.iamPlatformAdmin.createIdentityProvider).toHaveBeenCalledWith(
        expect.objectContaining({ type: "github", issuer: "", baseUrl: "https://ghe.example.com" }),
      ),
    );
  });

  it("shows the server error inside the dialog when create fails", async () => {
    const clients = mockApiClients({ createIdentityProvider: vi.fn().mockRejectedValue(new Error("already exists")) });
    const user = userEvent.setup();
    renderFeature(<IdentityProvidersList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Add identity provider" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("ID"), "x");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByText(/already exists/)).toBeTruthy();
  });

  it("edits a provider, locks id and type, and leaves the secret empty to keep it", async () => {
    const clients = mockApiClients();
    const user = userEvent.setup();
    renderFeature(<IdentityProvidersList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Edit Corp SSO" }));
    const dialog = await screen.findByRole("dialog");
    expect((within(dialog).getByLabelText("ID") as HTMLInputElement).disabled).toBe(true);
    expect(within(dialog).getByRole("combobox", { name: "Type" }).hasAttribute("disabled")).toBe(true);
    expect((within(dialog).getByLabelText("Client secret") as HTMLInputElement).value).toBe("");
    const name = within(dialog).getByLabelText("Display name");
    await user.clear(name);
    await user.type(name, "Corp SSO 2");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(clients.iamPlatformAdmin.updateIdentityProvider).toHaveBeenCalledWith({
        identityProviderId: "corp-sso",
        resource: {
          displayName: "Corp SSO 2",
          issuer: "https://sso.example.com",
          baseUrl: "",
          clientId: "client-1",
          clientSecret: "",
          scopes: ["openid", "email"],
          etag: "v7",
        },
        updateMask: { paths: ["display_name", "issuer", "base_url", "client_id", "scopes"] },
      }),
    );
    expect(await screen.findByText("Identity provider saved")).toBeTruthy();
  });

  it("toggles enabled for both api and config providers", async () => {
    const clients = mockApiClients();
    const user = userEvent.setup();
    renderFeature(<IdentityProvidersList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Disable Google" }));

    await waitFor(() =>
      expect(clients.iamPlatformAdmin.setIdentityProviderEnabled).toHaveBeenCalledWith({
        identityProviderId: "google",
        enabled: false,
      }),
    );
  });

  it("offers no Edit or Delete for config-sourced providers", async () => {
    renderFeature(<IdentityProvidersList apiClients={mockApiClients()} />);

    await screen.findByText("Google");
    expect(screen.queryByRole("button", { name: "Edit Google" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Delete Google" })).toBeNull();
    expect(screen.getByRole("button", { name: "Edit Corp SSO" })).toBeTruthy();
  });

  it("deletes an api provider only after typing its id", async () => {
    const clients = mockApiClients();
    const user = userEvent.setup();
    renderFeature(<IdentityProvidersList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Delete Corp SSO" }));
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "Delete identity provider" });
    expect((confirm as HTMLButtonElement).disabled).toBe(true);
    await user.type(within(dialog).getByLabelText("Type corp-sso to confirm"), "corp-sso");
    await user.click(confirm);

    await waitFor(() =>
      expect(clients.iamPlatformAdmin.deleteIdentityProvider).toHaveBeenCalledWith({ identityProviderId: "corp-sso" }),
    );
    expect(await screen.findByText("Identity provider deleted")).toBeTruthy();
  });

  it("surfaces the last-enabled-provider guard error on disable as a toast", async () => {
    const clients = mockApiClients({
      setIdentityProviderEnabled: vi.fn().mockRejectedValue(new Error("cannot disable the last enabled provider")),
    });
    const user = userEvent.setup();
    renderFeature(<IdentityProvidersList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Disable Corp SSO" }));

    expect(await screen.findByText(/last enabled provider/)).toBeTruthy();
  });
});
