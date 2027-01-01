import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, Builder } from "@minerva/api-client";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { BuildTriggerForm } from "./build-trigger-form";

const APPLICATIONS = [{ applicationId: "app-1", displayName: "web" }] as any;

function setup(triggerBuild: ReturnType<typeof vi.fn>) {
  const apiClients = {
    buildAdmin: { triggerBuild },
    gitCredentialAdmin: {
      listGitCredentials: vi.fn().mockResolvedValue({
        gitCredentials: [
          {
            gitCredentialId: "gcr-aaaaaaaaaa",
            displayName: "acme web",
            type: 3,
            host: "github.com",
            githubRepository: { repositoryFullName: "acme/web" },
          },
        ],
      }),
    },
  } as unknown as ApiClients;
  const onTriggered = vi.fn();
  renderFeature(
    <BuildTriggerForm
      apiClients={apiClients}
      projectId="project-1"
      environmentId="env-1"
      applications={APPLICATIONS}
      onTriggered={onTriggered}
    />,
  );
  return { onTriggered };
}

async function choose(label: string, option: string) {
  await userEvent.click(screen.getByRole("combobox", { name: label }));
  await userEvent.click(await screen.findByRole("option", { name: option }));
}

describe("BuildTriggerForm", () => {
  it("triggers a Buildpacks build from a git repository for the chosen application", async () => {
    const triggerBuild = vi.fn().mockResolvedValue({ buildId: "bld-1" });
    const { onTriggered } = setup(triggerBuild);

    await choose("Application", "web");
    await userEvent.type(screen.getByLabelText("Git URL"), "https://example.com/web.git");
    await userEvent.type(screen.getByLabelText("Git ref"), "main");
    await userEvent.type(screen.getByLabelText("Context directory"), "services/api");
    await userEvent.click(screen.getByRole("button", { name: "Trigger build" }));

    await waitFor(() =>
      expect(triggerBuild).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        applicationId: "app-1",
        destinationRepository: "",
        builder: Builder.BUILDPACKS,
        source: {
          source: {
            case: "git",
            value: {
              url: "https://example.com/web.git",
              ref: "main",
              contextDir: "services/api",
              dockerfilePath: "",
              credentialRef: "",
            },
          },
        },
      }),
    );
    await waitFor(() => expect(onTriggered).toHaveBeenCalledTimes(1));
  });

  it("sends the Dockerfile path only for a BuildKit build", async () => {
    const triggerBuild = vi.fn().mockResolvedValue({ buildId: "bld-4" });
    setup(triggerBuild);

    await userEvent.type(screen.getByLabelText("Git URL"), "https://example.com/web.git");
    expect(screen.queryByLabelText("Dockerfile path")).toBeNull();
    await choose("Builder", "BuildKit (Dockerfile)");
    await userEvent.type(screen.getByLabelText("Dockerfile path"), "deploy/Dockerfile.api");
    await userEvent.click(screen.getByRole("button", { name: "Trigger build" }));

    await waitFor(() =>
      expect(triggerBuild).toHaveBeenCalledWith(
        expect.objectContaining({
          builder: Builder.BUILDKIT,
          source: {
            source: {
              case: "git",
              value: {
                url: "https://example.com/web.git",
                ref: "",
                contextDir: "",
                dockerfilePath: "deploy/Dockerfile.api",
                credentialRef: "",
              },
            },
          },
        }),
      ),
    );
  });

  it("drops a typed Dockerfile path when the builder is switched back to Buildpacks", async () => {
    const triggerBuild = vi.fn().mockResolvedValue({ buildId: "bld-5" });
    setup(triggerBuild);

    await userEvent.type(screen.getByLabelText("Git URL"), "https://example.com/web.git");
    await choose("Builder", "BuildKit (Dockerfile)");
    await userEvent.type(screen.getByLabelText("Dockerfile path"), "Dockerfile.prod");
    await choose("Builder", "Buildpacks");
    await userEvent.click(screen.getByRole("button", { name: "Trigger build" }));

    await waitFor(() =>
      expect(triggerBuild).toHaveBeenCalledWith(
        expect.objectContaining({
          source: { source: { case: "git", value: expect.objectContaining({ dockerfilePath: "" }) } },
        }),
      ),
    );
  });

  it("sends the chosen Git credential so a private repository can be cloned", async () => {
    const triggerBuild = vi.fn().mockResolvedValue({ buildId: "bld-3" });
    setup(triggerBuild);

    await userEvent.type(screen.getByLabelText("Git URL"), "https://github.com/acme/web.git");
    await userEvent.click(await screen.findByRole("combobox", { name: "Git credential (private repositories)" }));
    await userEvent.click(await screen.findByRole("option", { name: /acme web \(GitHub App, acme\/web\)/ }));
    await userEvent.click(screen.getByRole("button", { name: "Trigger build" }));

    await waitFor(() =>
      expect(triggerBuild).toHaveBeenCalledWith(
        expect.objectContaining({
          source: {
            source: {
              case: "git",
              value: {
                url: "https://github.com/acme/web.git",
                ref: "",
                contextDir: "",
                dockerfilePath: "",
                credentialRef: "gcr-aaaaaaaaaa",
              },
            },
          },
        }),
      ),
    );
  });

  it("lets the Git URL stay empty once a GitHub App credential names the repository", async () => {
    const triggerBuild = vi.fn().mockResolvedValue({ buildId: "bld-5" });
    setup(triggerBuild);

    expect((screen.getByRole("button", { name: "Trigger build" }) as HTMLButtonElement).disabled).toBe(true);
    await userEvent.click(screen.getByRole("combobox", { name: "Git credential (private repositories)" }));
    await userEvent.click(await screen.findByRole("option", { name: /acme web/ }));
    expect(await screen.findByPlaceholderText("Taken from the credential: acme/web")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Trigger build" }));

    await waitFor(() =>
      expect(triggerBuild).toHaveBeenCalledWith(
        expect.objectContaining({
          source: {
            source: {
              case: "git",
              value: { url: "", ref: "", contextDir: "", dockerfilePath: "", credentialRef: "gcr-aaaaaaaaaa" },
            },
          },
        }),
      ),
    );
  });

  it("sends an existing image source without a builder", async () => {
    const triggerBuild = vi.fn().mockResolvedValue({ buildId: "bld-2" });
    setup(triggerBuild);

    await choose("Source", "Existing image");
    await userEvent.type(screen.getByLabelText("Image"), "registry.example.com/p/web@sha256:abc");
    await userEvent.type(screen.getByLabelText("Destination repository"), "web");
    await userEvent.click(screen.getByRole("button", { name: "Trigger build" }));

    await waitFor(() =>
      expect(triggerBuild).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        applicationId: "",
        destinationRepository: "web",
        builder: Builder.UNSPECIFIED,
        source: { source: { case: "existingImage", value: "registry.example.com/p/web@sha256:abc" } },
      }),
    );
  });

  it("disables the button until the source is filled in", () => {
    setup(vi.fn());
    expect((screen.getByRole("button", { name: "Trigger build" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("shows the server's error message when the trigger fails", async () => {
    setup(vi.fn().mockRejectedValue(new ConnectError("environment not found", Code.NotFound)));

    await userEvent.type(screen.getByLabelText("Git URL"), "https://example.com/web.git");
    await userEvent.click(screen.getByRole("button", { name: "Trigger build" }));

    expect(await screen.findByText(/environment not found/)).toBeTruthy();
  });
});
