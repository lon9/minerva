import {
  type ApiClients,
  type Application,
  ResourcePhase,
  type Workspace,
  WorkspaceNetwork,
} from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { WorkspaceList } from "./workspace-list";

const scope = { projectId: "project-1", environmentId: "env-1" };

const workspace = {
  workspaceId: "ws-0123456789",
  name: "try",
  displayName: "try",
  image: "docker.io/library/debian:trixie-slim",
  network: WorkspaceNetwork.INTERNET,
  applicationAccess: [],
  status: { phase: ResourcePhase.AVAILABLE, reason: "Ready", message: "ready" },
} as Workspace;

function render(workspaces: Workspace[] = [workspace]) {
  const apiClients = {
    workspaceAdmin: {
      listWorkspaces: vi.fn().mockResolvedValue({ workspaces, nextPageToken: "" }),
      deleteWorkspace: vi.fn().mockResolvedValue({}),
      createWorkspace: vi.fn().mockResolvedValue({ ...workspace, workspaceId: "ws-new" }),
      listWorkspaceImages: vi
        .fn()
        .mockResolvedValue({ images: ["docker.io/library/debian:trixie-slim"], projectImagePrefix: "" }),
    },
    applicationAdmin: {
      listApplications: vi.fn().mockResolvedValue({
        applications: [
          {
            applicationId: "app-1",
            name: "postgres",
            displayName: "postgres",
            status: { phase: ResourcePhase.AVAILABLE },
          },
          { applicationId: "app-2", name: "broken", displayName: "broken", status: { phase: ResourcePhase.FAILED } },
        ] as Application[],
      }),
    },
  } as unknown as ApiClients;
  renderFeature(
    <CurrentProjectProvider {...scope}>
      <WorkspaceList apiClients={apiClients} />
    </CurrentProjectProvider>,
  );
  return apiClients;
}

describe("WorkspaceList", () => {
  it("shows which workspaces can reach the internet", async () => {
    const apiClients = render();

    expect(await screen.findByText("try")).toBeTruthy();
    expect(screen.getByText("Internet")).toBeTruthy();
    expect(apiClients.workspaceAdmin.listWorkspaces).toHaveBeenCalledWith(scope);
  });

  it("shows the Applications a workspace can reach, and none for a closed one", async () => {
    render([
      {
        ...workspace,
        network: WorkspaceNetwork.NONE,
        applicationAccess: [{ application: "postgres", ports: [5432] }],
      } as Workspace,
    ]);

    expect(await screen.findByText("Applications: postgres:5432")).toBeTruthy();
    expect(screen.queryByText("Internet")).toBeNull();
  });

  it("asks before deleting, because the files are lost", async () => {
    const user = userEvent.setup();
    const apiClients = render();

    await user.click(await screen.findByRole("button", { name: "Delete" }));
    expect(apiClients.workspaceAdmin.deleteWorkspace).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/files are lost/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));

    await waitFor(() =>
      expect(apiClients.workspaceAdmin.deleteWorkspace).toHaveBeenCalledWith({
        ...scope,
        workspaceId: "ws-0123456789",
      }),
    );
  });

  it("creates a workspace that can reach only the Applications and ports ticked", async () => {
    const user = userEvent.setup();
    const apiClients = render();

    await user.click(await screen.findByRole("button", { name: "Create workspace" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "try2");
    await user.type(within(dialog).getByLabelText("Image"), "docker.io/library/debian:trixie-slim");
    await user.click(await within(dialog).findByRole("checkbox", { name: "postgres" }));
    await user.type(within(dialog).getByLabelText("Ports of postgres"), "5432");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(apiClients.workspaceAdmin.createWorkspace).toHaveBeenCalledWith({
        ...scope,
        name: "try2",
        displayName: "try2",
        image: "docker.io/library/debian:trixie-slim",
        network: WorkspaceNetwork.NONE,
        ttlSeconds: 3600,
        applicationAccess: [{ application: "postgres", ports: [5432] }],
      }),
    );
  });

  it("offers only Applications that are available, and refuses a ticked one without a valid port", async () => {
    const user = userEvent.setup();
    const apiClients = render();

    await user.click(await screen.findByRole("button", { name: "Create workspace" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "try2");
    await user.type(within(dialog).getByLabelText("Image"), "debian");
    await user.click(await within(dialog).findByRole("checkbox", { name: "postgres" }));
    expect(within(dialog).queryByRole("checkbox", { name: "broken" })).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    expect(apiClients.workspaceAdmin.createWorkspace).not.toHaveBeenCalled();
  });
});
