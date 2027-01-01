import { type AiCredential, AiProvider } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { AiCredentialForm } from "./ai-credential-form";

const EXISTING = {
  aiCredentialId: "cred-1",
  provider: AiProvider.OPENAI_COMPATIBLE,
  baseUrl: "https://llm.example.com",
  fastModel: "fast",
  smartModel: "smart",
} as AiCredential;

function renderForm(existing?: AiCredential, onSave = vi.fn().mockResolvedValue(undefined)) {
  const onDone = vi.fn();
  render(
    <QueryClientProvider client={new QueryClient()}>
      <AiCredentialForm existing={existing} onSave={onSave} onDone={onDone} />
    </QueryClientProvider>,
  );
  return { onSave, onDone, submit: () => screen.getByRole("button", { name: /.+/ }) };
}

describe("AiCredentialForm", () => {
  it("lets an existing credential keep its stored key when base_url is unchanged", async () => {
    const { onSave, onDone, submit } = renderForm(EXISTING);

    await userEvent.click(submit());

    expect(onSave).toHaveBeenCalledWith({
      provider: AiProvider.OPENAI_COMPATIBLE,
      baseUrl: "https://llm.example.com",
      apiKey: "",
      fastModel: "fast",
      smartModel: "smart",
    });
    await vi.waitFor(() => expect(onDone).toHaveBeenCalled());
  });

  it("requires the key again once base_url changes", async () => {
    const { onSave, submit } = renderForm(EXISTING);

    const baseUrl = screen.getByDisplayValue("https://llm.example.com");
    await userEvent.type(baseUrl, "/v2");

    expect((submit() as HTMLButtonElement).disabled).toBe(true);
    expect(onSave).not.toHaveBeenCalled();
  });

  it("requires a key when registering a new credential", () => {
    const { submit } = renderForm();

    expect((submit() as HTMLButtonElement).disabled).toBe(true);
  });
});
