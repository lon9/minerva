import { Code, ConnectError } from "@connectrpc/connect";
import { AiCredentialScope, AiProvider, type ApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { AiSettings } from "./ai-settings";

const credential = (overrides: Record<string, unknown> = {}) => ({
  aiCredentialId: "cred-1",
  etag: "cred-etag",
  scope: AiCredentialScope.PROJECT,
  scopeId: "project-1",
  provider: AiProvider.OPENAI_COMPATIBLE,
  baseUrl: "https://llm.example.com/v1",
  apiKeySet: true,
  fastModel: "fast-1",
  smartModel: "smart-1",
  enabled: true,
  lastError: "",
  warnings: [] as string[],
  ...overrides,
});

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    ai: {
      listAiCredentials: vi.fn().mockResolvedValue({ credentials: [] }),
      getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: false }),
      createAiCredential: vi.fn().mockResolvedValue(credential()),
      updateAiCredential: vi.fn().mockResolvedValue(credential()),
      deleteAiCredential: vi.fn().mockResolvedValue({}),
      setAiCredentialEnabled: vi.fn().mockResolvedValue(credential({ enabled: false })),
      verifyAiCredential: vi.fn().mockResolvedValue(credential()),
      getAiUsage: vi.fn().mockResolvedValue({ days: [] }),
      ...overrides,
    },
  } as unknown as ApiClients;
}

function renderSettings(clients: ApiClients) {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1" environmentId="env-1">
      <AiSettings apiClients={clients} />
    </CurrentProjectProvider>,
  );
}

describe("AiSettings", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("says AI features are unavailable when no credential resolves", async () => {
    renderSettings(createMockApiClients());

    expect(await screen.findByText("AI features are not available for this project")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Register credential" })).toBeTruthy();
  });

  it("shows where the effective credential comes from", async () => {
    const clients = createMockApiClients({
      getEffectiveAiCredential: vi.fn().mockResolvedValue({
        available: true,
        sourceScope: AiCredentialScope.ORGANIZATION,
        provider: AiProvider.ANTHROPIC,
        fastModel: "haiku",
        smartModel: "sonnet",
      }),
    });

    renderSettings(clients);

    expect(await screen.findByText("AI features are available")).toBeTruthy();
    expect(screen.getByText(/Organization/)).toBeTruthy();
    expect(clients.ai.getEffectiveAiCredential).toHaveBeenCalledWith({ projectId: "project-1" });
  });

  it("lists the project credential without ever showing the key", async () => {
    const clients = createMockApiClients({
      listAiCredentials: vi
        .fn()
        .mockResolvedValue({ credentials: [credential({ warnings: ["model has no tool use"] })] }),
    });

    renderSettings(clients);

    expect(await screen.findByText("https://llm.example.com/v1")).toBeTruthy();
    expect(screen.getByText("fast-1")).toBeTruthy();
    expect(screen.getByText("smart-1")).toBeTruthy();
    expect(screen.getByText("model has no tool use")).toBeTruthy();
    expect(clients.ai.listAiCredentials).toHaveBeenCalledWith({
      scope: AiCredentialScope.PROJECT,
      scopeId: "project-1",
    });
  });

  it("shows the last verification error", async () => {
    const clients = createMockApiClients({
      listAiCredentials: vi.fn().mockResolvedValue({ credentials: [credential({ lastError: "401 from provider" })] }),
    });

    renderSettings(clients);

    expect(await screen.findByText("401 from provider")).toBeTruthy();
  });

  it("registers an OpenAI-compatible credential for the project", async () => {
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
        scope: AiCredentialScope.PROJECT,
        scopeId: "project-1",
        provider: AiProvider.OPENAI_COMPATIBLE,
        baseUrl: "https://llm.example.com/v1",
        apiKey: "sk-secret",
        fastModel: "fast-1",
        smartModel: "smart-1",
      }),
    );
  });

  it("masks the API key input", async () => {
    const user = userEvent.setup();
    renderSettings(createMockApiClients());

    await user.click(await screen.findByRole("button", { name: "Register credential" }));
    const dialog = await screen.findByRole("dialog");

    expect((within(dialog).getByLabelText("API key") as HTMLInputElement).type).toBe("password");
  });

  it("shows the server's message when registering is refused", async () => {
    const clients = createMockApiClients({
      createAiCredential: vi
        .fn()
        .mockRejectedValue(new ConnectError("credential verification failed: [redacted]", Code.InvalidArgument)),
    });
    const user = userEvent.setup();
    renderSettings(clients);

    await user.click(await screen.findByRole("button", { name: "Register credential" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Base URL"), "https://llm.example.com/v1");
    await user.type(within(dialog).getByLabelText("API key"), "sk-secret");
    await user.type(within(dialog).getByLabelText("Fast model"), "f");
    await user.type(within(dialog).getByLabelText("Smart model"), "s");
    await user.click(within(dialog).getByRole("button", { name: "Register" }));

    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    expect(within(dialog).getByRole("alert").textContent).toContain("credential verification failed");
  });

  it("keeps the stored key when the API key is left blank on edit", async () => {
    const clients = createMockApiClients({
      listAiCredentials: vi.fn().mockResolvedValue({ credentials: [credential()] }),
    });
    const user = userEvent.setup();
    renderSettings(clients);

    await user.click(await screen.findByRole("button", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog");
    const smart = within(dialog).getByLabelText("Smart model");
    await user.clear(smart);
    await user.type(smart, "smart-2");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(clients.ai.updateAiCredential).toHaveBeenCalledWith({
        aiCredentialId: "cred-1",
        resource: {
          baseUrl: "https://llm.example.com/v1",
          apiKey: "",
          fastModel: "fast-1",
          smartModel: "smart-2",
          etag: "cred-etag",
        },
        updateMask: { paths: ["base_url", "fast_model", "smart_model"] },
      }),
    );
  });

  it("disables, verifies and deletes the credential", async () => {
    const clients = createMockApiClients({
      listAiCredentials: vi.fn().mockResolvedValue({ credentials: [credential()] }),
    });
    const user = userEvent.setup();
    renderSettings(clients);

    await user.click(await screen.findByRole("button", { name: "Disable" }));
    await waitFor(() =>
      expect(clients.ai.setAiCredentialEnabled).toHaveBeenCalledWith({ aiCredentialId: "cred-1", enabled: false }),
    );

    await user.click(screen.getByRole("button", { name: "Verify" }));
    await waitFor(() => expect(clients.ai.verifyAiCredential).toHaveBeenCalledWith({ aiCredentialId: "cred-1" }));

    await user.click(screen.getByRole("button", { name: "Delete" }));
    const confirm = await screen.findByRole("alertdialog");
    expect(within(confirm).queryByText(/cred-1/)).toBeNull();
    await user.type(within(confirm).getByRole("textbox"), "OpenAI-compatible");
    await user.click(within(confirm).getByRole("button", { name: "Delete credential" }));
    await waitFor(() => expect(clients.ai.deleteAiCredential).toHaveBeenCalledWith({ aiCredentialId: "cred-1" }));
  });

  it("offers a retry when the list cannot be loaded", async () => {
    const clients = createMockApiClients({
      listAiCredentials: vi.fn().mockRejectedValue(new ConnectError("boom", Code.Unavailable)),
    });

    renderSettings(clients);

    expect(await screen.findByText("Could not load AI settings")).toBeTruthy();
  });
});
