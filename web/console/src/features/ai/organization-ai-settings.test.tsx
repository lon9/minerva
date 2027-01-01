import { Code, ConnectError } from "@connectrpc/connect";
import { AiCredentialScope, AiProvider, type ApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { CurrentOrganizationProvider } from "../../lib/current-organization-context";
import { renderFeature } from "../../test/render-feature";
import { OrganizationAiSettings } from "./organization-ai-settings";

const credential = (overrides: Record<string, unknown> = {}) => ({
  aiCredentialId: "cred-org-1",
  scope: AiCredentialScope.ORGANIZATION,
  scopeId: "org-1",
  provider: AiProvider.ANTHROPIC,
  baseUrl: "",
  apiKeySet: true,
  fastModel: "haiku",
  smartModel: "sonnet",
  enabled: true,
  lastError: "",
  warnings: [] as string[],
  ...overrides,
});

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    ai: {
      listAiCredentials: vi.fn().mockResolvedValue({ credentials: [] }),
      createAiCredential: vi.fn().mockResolvedValue(credential()),
      updateAiCredential: vi.fn().mockResolvedValue(credential()),
      deleteAiCredential: vi.fn().mockResolvedValue({}),
      setAiCredentialEnabled: vi.fn().mockResolvedValue(credential({ enabled: false })),
      verifyAiCredential: vi.fn().mockResolvedValue(credential()),
      ...overrides,
    },
  } as unknown as ApiClients;
}

function renderSettings(clients: ApiClients) {
  return renderFeature(
    <CurrentOrganizationProvider organizationId="org-1">
      <OrganizationAiSettings apiClients={clients} />
    </CurrentOrganizationProvider>,
  );
}

describe("OrganizationAiSettings", () => {
  it("lists the credential of the current organization", async () => {
    const clients = createMockApiClients({
      listAiCredentials: vi.fn().mockResolvedValue({ credentials: [credential()] }),
    });

    renderSettings(clients);

    expect(await screen.findByText("haiku")).toBeTruthy();
    expect(screen.getByText("sonnet")).toBeTruthy();
    expect(clients.ai.listAiCredentials).toHaveBeenCalledWith({
      scope: AiCredentialScope.ORGANIZATION,
      scopeId: "org-1",
    });
  });

  it("registers a credential at the organization scope", async () => {
    const clients = createMockApiClients();
    const user = userEvent.setup();
    renderSettings(clients);

    await user.click(await screen.findByRole("button", { name: "Register credential" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Base URL"), "https://llm.example.com/v1");
    await user.type(within(dialog).getByLabelText("API key"), "sk-secret");
    await user.type(within(dialog).getByLabelText("Fast model"), "fast-1");
    await user.type(within(dialog).getByLabelText("Smart model"), "smart-1");
    await user.click(within(dialog).getByRole("button", { name: "Register" }));

    await waitFor(() =>
      expect(clients.ai.createAiCredential).toHaveBeenCalledWith({
        scope: AiCredentialScope.ORGANIZATION,
        scopeId: "org-1",
        provider: AiProvider.OPENAI_COMPATIBLE,
        baseUrl: "https://llm.example.com/v1",
        apiKey: "sk-secret",
        fastModel: "fast-1",
        smartModel: "smart-1",
      }),
    );
  });

  it("explains that only owners can manage it instead of offering a retry", async () => {
    const clients = createMockApiClients({
      listAiCredentials: vi.fn().mockRejectedValue(new ConnectError("denied", Code.PermissionDenied)),
    });

    renderSettings(clients);

    expect(await screen.findByText("Only organization owners can manage the AI credential")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Register credential" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("offers a retry when the list cannot be loaded for another reason", async () => {
    const clients = createMockApiClients({
      listAiCredentials: vi.fn().mockRejectedValue(new ConnectError("boom", Code.Unavailable)),
    });

    renderSettings(clients);

    expect(await screen.findByText("Could not load AI settings")).toBeTruthy();
  });
});
