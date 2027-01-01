import { Code, ConnectError } from "@connectrpc/connect";
import { AiProvider, type OperatorApiClients } from "@minerva/api-client";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { AiCredentialPage } from "./ai-credential-page";

const credential = {
  aiCredentialId: "cred-1",
  etag: "cred-etag",
  provider: AiProvider.OPENAI_COMPATIBLE,
  baseUrl: "https://llm.example.com/v1",
  fastModel: "fast-1",
  smartModel: "smart-1",
  enabled: true,
  apiKeySet: true,
  lastError: "",
  warnings: ["model smart-1 has unverified tool support"],
};

function mockApiClients(overrides: Record<string, unknown> = {}): OperatorApiClients {
  return {
    aiOperator: {
      getOperatorAiCredential: vi.fn().mockResolvedValue(credential),
      createOperatorAiCredential: vi.fn().mockResolvedValue(credential),
      updateOperatorAiCredential: vi.fn().mockResolvedValue(credential),
      setOperatorAiCredentialEnabled: vi.fn().mockResolvedValue(credential),
      verifyOperatorAiCredential: vi.fn().mockResolvedValue(credential),
      deleteOperatorAiCredential: vi.fn().mockResolvedValue({}),
      ...overrides,
    } as any,
  } as OperatorApiClients;
}

describe("AiCredentialPage", () => {
  it("shows the credential with models and warnings but never the key", async () => {
    renderFeature(<AiCredentialPage apiClients={mockApiClients()} />);

    expect(await screen.findByText("fast-1")).toBeTruthy();
    expect(screen.getByText("smart-1")).toBeTruthy();
    expect(screen.getByText("model smart-1 has unverified tool support")).toBeTruthy();
    expect(screen.queryByLabelText("API key")).toBeNull();
  });

  it("offers registration when no operator credential exists", async () => {
    const getOperatorAiCredential = vi.fn().mockRejectedValue(new ConnectError("none", Code.NotFound));
    renderFeature(<AiCredentialPage apiClients={mockApiClients({ getOperatorAiCredential })} />);

    expect(await screen.findByText("No operator credential is registered")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Register credential" })).toBeTruthy();
  });

  it("shows a retryable error for failures other than not-found", async () => {
    const getOperatorAiCredential = vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable));
    renderFeature(<AiCredentialPage apiClients={mockApiClients({ getOperatorAiCredential })} />);

    expect(await screen.findByText("Could not load AI settings")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("registers a credential with the typed key", async () => {
    const user = userEvent.setup();
    const getOperatorAiCredential = vi.fn().mockRejectedValue(new ConnectError("none", Code.NotFound));
    const createOperatorAiCredential = vi.fn().mockResolvedValue(credential);
    renderFeature(
      <AiCredentialPage apiClients={mockApiClients({ getOperatorAiCredential, createOperatorAiCredential })} />,
    );

    await user.click(await screen.findByRole("button", { name: "Register credential" }));
    await user.type(screen.getByLabelText("Base URL"), "https://llm.example.com/v1");
    await user.type(screen.getByLabelText("API key"), "sk-secret");
    await user.type(screen.getByLabelText("Fast model"), "fast-1");
    await user.type(screen.getByLabelText("Smart model"), "smart-1");
    await user.click(screen.getByRole("button", { name: "Register" }));

    await waitFor(() => expect(createOperatorAiCredential).toHaveBeenCalledTimes(1));
    expect(createOperatorAiCredential.mock.calls[0][0]).toMatchObject({
      provider: AiProvider.OPENAI_COMPATIBLE,
      baseUrl: "https://llm.example.com/v1",
      apiKey: "sk-secret",
      fastModel: "fast-1",
      smartModel: "smart-1",
    });
  });

  it("keeps the stored key when editing with a blank key field", async () => {
    const user = userEvent.setup();
    const updateOperatorAiCredential = vi.fn().mockResolvedValue(credential);
    renderFeature(<AiCredentialPage apiClients={mockApiClients({ updateOperatorAiCredential })} />);

    await user.click(await screen.findByRole("button", { name: "Edit" }));
    const smart = screen.getByLabelText("Smart model");
    await user.clear(smart);
    await user.type(smart, "smart-2");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(updateOperatorAiCredential).toHaveBeenCalledTimes(1));
    expect(updateOperatorAiCredential.mock.calls[0][0]).toMatchObject({
      aiCredentialId: "cred-1",
      resource: { apiKey: "", smartModel: "smart-2", etag: "cred-etag" },
      updateMask: { paths: ["base_url", "fast_model", "smart_model"] },
    });
  });

  it("toggles and verifies the credential", async () => {
    const user = userEvent.setup();
    const setOperatorAiCredentialEnabled = vi.fn().mockResolvedValue(credential);
    const verifyOperatorAiCredential = vi.fn().mockResolvedValue(credential);
    renderFeature(
      <AiCredentialPage apiClients={mockApiClients({ setOperatorAiCredentialEnabled, verifyOperatorAiCredential })} />,
    );

    await user.click(await screen.findByRole("button", { name: "Disable" }));
    await waitFor(() =>
      expect(setOperatorAiCredentialEnabled.mock.calls[0][0]).toMatchObject({
        aiCredentialId: "cred-1",
        enabled: false,
      }),
    );

    await user.click(screen.getByRole("button", { name: "Verify" }));
    await waitFor(() =>
      expect(verifyOperatorAiCredential.mock.calls[0][0]).toMatchObject({ aiCredentialId: "cred-1" }),
    );
  });

  it("deletes only after typing the credential id", async () => {
    const user = userEvent.setup();
    const deleteOperatorAiCredential = vi.fn().mockResolvedValue({});
    renderFeature(<AiCredentialPage apiClients={mockApiClients({ deleteOperatorAiCredential })} />);

    await user.click(await screen.findByRole("button", { name: "Delete" }));
    await user.click(screen.getByRole("button", { name: "Delete credential" }));
    expect(deleteOperatorAiCredential).not.toHaveBeenCalled();

    await user.type(screen.getByLabelText("Type OpenAI-compatible to confirm"), "OpenAI-compatible");
    await user.click(screen.getByRole("button", { name: "Delete credential" }));
    await waitFor(() =>
      expect(deleteOperatorAiCredential.mock.calls[0][0]).toMatchObject({ aiCredentialId: "cred-1" }),
    );
  });
});
