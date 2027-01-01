import { type ApiClients, Builder } from "@minerva/api-client";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { BuildTriggerForm } from "./build-trigger-form";

describe("BuildTriggerForm on an arm64 cluster", () => {
  it("offers no Buildpacks and builds with BuildKit", async () => {
    const triggerBuild = vi.fn().mockResolvedValue({ buildId: "bld-1" });
    const apiClients = {
      buildAdmin: { triggerBuild },
      projectAdmin: { getProject: vi.fn().mockResolvedValue({ clusterArch: "arm64" }) },
      gitCredentialAdmin: { listGitCredentials: vi.fn().mockResolvedValue({ gitCredentials: [] }) },
    } as unknown as ApiClients;
    renderFeature(
      <BuildTriggerForm
        apiClients={apiClients}
        projectId="project-1"
        environmentId="env-1"
        applications={[]}
        onTriggered={vi.fn()}
      />,
    );

    expect(await screen.findByText(/Buildpacks is not available/)).toBeTruthy();
    await userEvent.click(screen.getByRole("combobox", { name: "Builder" }));
    expect(screen.queryByRole("option", { name: /Buildpacks/ })).toBeNull();
    await userEvent.keyboard("{Escape}");
    await userEvent.type(screen.getByLabelText("Git URL"), "https://example.com/web.git");
    await userEvent.click(screen.getByRole("button", { name: "Trigger build" }));

    await waitFor(() =>
      expect(triggerBuild).toHaveBeenCalledWith(expect.objectContaining({ builder: Builder.BUILDKIT })),
    );
  });
});
