import type { ApiClients } from "@minerva/api-client";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { FunctionDeployForm } from "./function-deploy-form";
import { createMockApiClients, ENV_ID, FN_ID, PROJECT_ID } from "./test-fixtures";

function renderForm(apiClients: ApiClients = createMockApiClients()) {
  renderFeature(
    <FunctionDeployForm apiClients={apiClients} projectId={PROJECT_ID} environmentId={ENV_ID} functionId={FN_ID} />,
  );
  return apiClients;
}

async function chooseImageSource(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("combobox", { name: "Source" }));
  await user.click(await screen.findByRole("option", { name: "Existing image" }));
}

async function deployExistingImage(user: ReturnType<typeof userEvent.setup>, image = "reg/f@sha256:abc") {
  await chooseImageSource(user);
  await user.type(screen.getByLabelText("Image"), image);
}

describe("FunctionDeployForm", () => {
  it("deploys from a git repository with entry point and runtime", async () => {
    const user = userEvent.setup();
    const apiClients = renderForm();

    await user.type(screen.getByLabelText("Git URL"), "https://example.com/r.git");
    await user.type(screen.getByLabelText("Git ref"), "main");
    await user.type(screen.getByLabelText("Entry point"), "Handler");
    await user.click(screen.getByRole("combobox", { name: "Runtime" }));
    await user.click(await screen.findByRole("option", { name: "Go" }));
    await user.click(screen.getByRole("button", { name: "Deploy" }));

    await waitFor(() =>
      expect(apiClients.functionAdmin.deployFunction).toHaveBeenCalledWith(
        expect.objectContaining({
          projectId: PROJECT_ID,
          environmentId: ENV_ID,
          functionId: FN_ID,
          entryPoint: "Handler",
          runtime: "go",
          source: {
            source: { case: "git", value: expect.objectContaining({ url: "https://example.com/r.git", ref: "main" }) },
          },
        }),
      ),
    );
    expect(await screen.findByText("Build b-1 started.")).toBeTruthy();
  });

  it("deploys without a Git URL once a GitHub App credential names the repository", async () => {
    const user = userEvent.setup();
    const apiClients = renderForm(
      createMockApiClients({
        gitCredentialAdmin: {
          listGitCredentials: vi.fn().mockResolvedValue({
            gitCredentials: [
              {
                gitCredentialId: "gcr-app",
                displayName: "acme hello",
                type: 3,
                host: "github.com",
                githubRepository: { repositoryFullName: "acme/hello" },
              },
            ],
          }),
        },
      }),
    );

    await user.click(screen.getByRole("combobox", { name: /git credential/i }));
    await user.click(await screen.findByRole("option", { name: /acme hello/ }));
    await user.type(screen.getByLabelText("Entry point"), "Handler");
    expect(await screen.findByPlaceholderText("Taken from the credential: acme/hello")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Deploy" }));

    await waitFor(() =>
      expect(apiClients.functionAdmin.deployFunction).toHaveBeenCalledWith(
        expect.objectContaining({
          entryPoint: "Handler",
          source: { source: { case: "git", value: expect.objectContaining({ url: "", credentialRef: "gcr-app" }) } },
        }),
      ),
    );
  });

  it("deploys an existing image without entry point or runtime", async () => {
    const user = userEvent.setup();
    const apiClients = renderForm();

    await deployExistingImage(user, "reg.example.com/f@sha256:abc");
    await user.click(screen.getByRole("button", { name: "Deploy" }));

    await waitFor(() =>
      expect(apiClients.functionAdmin.deployFunction).toHaveBeenCalledWith(
        expect.objectContaining({
          entryPoint: "",
          runtime: "",
          source: { source: { case: "existingImage", value: "reg.example.com/f@sha256:abc" } },
        }),
      ),
    );
  });

  it("deploys with literal environment variables and the chosen config revision", async () => {
    const user = userEvent.setup();
    const apiClients = renderForm();

    await deployExistingImage(user);
    await user.type(screen.getByLabelText("Environment variables"), "LOG_LEVEL=debug{Enter}URL=http://x?a=b");
    await user.click(screen.getByRole("combobox", { name: "Config" }));
    await user.click(await screen.findByRole("option", { name: "app-2" }));
    await user.click(screen.getByRole("button", { name: "Deploy" }));

    await waitFor(() =>
      expect(apiClients.functionAdmin.deployFunction).toHaveBeenCalledWith(
        expect.objectContaining({
          container: {
            env: [
              { name: "LOG_LEVEL", value: "debug" },
              { name: "URL", value: "http://x?a=b" },
            ],
          },
          configRef: "app-2",
        }),
      ),
    );
  });

  it("rejects a malformed environment variable line before deploying", async () => {
    const user = userEvent.setup();
    const apiClients = renderForm();

    await deployExistingImage(user);
    await user.type(screen.getByLabelText("Environment variables"), "NOEQ");
    await user.click(screen.getByRole("button", { name: "Deploy" }));

    expect(await screen.findByText(/Environment variables: line 1/)).toBeTruthy();
    expect(apiClients.functionAdmin.deployFunction).not.toHaveBeenCalled();
  });

  it("keeps Deploy disabled until the git source has an entry point", async () => {
    const user = userEvent.setup();
    renderForm();

    await user.type(screen.getByLabelText("Git URL"), "https://example.com/r.git");

    expect((screen.getByRole("button", { name: "Deploy" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("surfaces the server's error when deploy fails", async () => {
    const user = userEvent.setup();
    renderForm(
      createMockApiClients({
        functionAdmin: { deployFunction: vi.fn().mockRejectedValue(new Error("builder not configured")) },
      }),
    );

    await deployExistingImage(user);
    await user.click(screen.getByRole("button", { name: "Deploy" }));

    expect(await screen.findByText(/builder not configured/)).toBeTruthy();
  });
});
