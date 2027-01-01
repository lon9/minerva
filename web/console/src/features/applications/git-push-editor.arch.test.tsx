import type { ApiClients } from "@minerva/api-client";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { GitPushEditor } from "./git-push-editor";

describe("GitPushEditor on an arm64 cluster", () => {
  it("offers only BuildKit and saves it", async () => {
    const onSave = vi.fn();
    const apiClients = {
      projectAdmin: { getProject: vi.fn().mockResolvedValue({ clusterArch: "arm64" }) },
      gitCredentialAdmin: { listGitCredentials: vi.fn().mockResolvedValue({ gitCredentials: [] }) },
    } as unknown as ApiClients;
    renderFeature(
      <GitPushEditor
        apiClients={apiClients}
        projectId="project-1"
        environmentId="env-1"
        applicationId="app-1"
        disabled={false}
        onSave={onSave}
      />,
    );

    expect(await screen.findByText(/Buildpacks is not available/)).toBeTruthy();
    await userEvent.click(screen.getByRole("combobox", { name: "Builder" }));
    expect(screen.queryByRole("option", { name: "buildpacks" })).toBeNull();
    await userEvent.keyboard("{Escape}");
    await userEvent.click(screen.getByRole("checkbox"));
    await userEvent.type(screen.getByLabelText("Branch"), "main");
    await userEvent.type(screen.getByLabelText(/URL/), "https://example.com/web.git");
    await userEvent.click(screen.getByRole("button", { name: /save/i }));

    await waitFor(() => expect(onSave).toHaveBeenCalledWith(expect.objectContaining({ builder: "buildkit" })));
  });
});
