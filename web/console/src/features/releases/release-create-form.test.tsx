import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, RolloutType } from "@minerva/api-client";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { buildStatus } from "../../test/status-fixtures";
import { ReleaseCreateForm } from "./release-create-form";

const BUILDS = [
  {
    buildId: "bld-ok-0000-1111",
    status: buildStatus(3),
    imageRef: "reg/p/web@sha256:aaa",
    resolvedCommit: "abc1234def5678",
    startTime: { seconds: 1_700_000_000n, nanos: 0 },
  },
  { buildId: "bld-running", status: buildStatus(2), imageRef: "", resolvedCommit: "fff0000", startTime: undefined },
];

function setup(createRelease: ReturnType<typeof vi.fn>) {
  const apiClients = {
    buildAdmin: { listBuilds: vi.fn().mockResolvedValue({ builds: BUILDS }) },
    releaseAdmin: { createRelease },
    configAdmin: {
      listConfigRevisions: vi.fn().mockResolvedValue({
        configRevisions: [{ name: "app-2", configName: "app", revision: 2 }],
      }),
    },
  } as unknown as ApiClients;
  const onCreated = vi.fn();
  renderFeature(
    <ReleaseCreateForm
      apiClients={apiClients}
      projectId="project-1"
      environmentId="env-1"
      applicationId="app-1"
      onCreated={onCreated}
    />,
  );
  return { apiClients, onCreated };
}

async function choose(label: string, option: string | RegExp) {
  await userEvent.click(screen.getByRole("combobox", { name: label }));
  await userEvent.click(await screen.findByRole("option", { name: option }));
}

describe("ReleaseCreateForm", () => {
  it("offers only succeeded builds of the application", async () => {
    const { apiClients } = setup(vi.fn());

    await userEvent.click(await screen.findByRole("combobox", { name: "Build" }));
    expect(await screen.findByRole("option", { name: /abc1234/ })).toBeTruthy();
    expect(screen.queryByRole("option", { name: /fff0000/ })).toBeNull();
    expect(apiClients.buildAdmin.listBuilds).toHaveBeenCalledWith({
      projectId: "project-1",
      environmentId: "env-1",
      applicationId: "app-1",
    });
  });

  it("labels a build by its commit and start time, not by its UUID", async () => {
    setup(vi.fn());

    await userEvent.click(await screen.findByRole("combobox", { name: "Build" }));
    const option = await screen.findByRole("option", { name: /abc1234/ });
    expect(option.textContent).toContain("abc1234");
    expect(option.textContent).toContain("bld-ok-0");
    expect(option.textContent).not.toContain("bld-ok-0000-1111");
    expect(option.textContent).not.toContain("sha256");
  });

  it("creates a rolling-update release for the chosen build and port", async () => {
    const createRelease = vi.fn().mockResolvedValue({ releaseId: "rel-1" });
    const { onCreated } = setup(createRelease);

    await choose("Build", /abc1234/);
    await userEvent.type(screen.getByLabelText("Port"), "8080");
    await userEvent.click(screen.getByRole("button", { name: "Create release" }));

    await waitFor(() =>
      expect(createRelease).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        applicationId: "app-1",
        buildId: "bld-ok-0000-1111",
        container: { port: 8080, env: [] },
        configRef: "",
        rolloutStrategy: { type: RolloutType.ROLLING_UPDATE, canarySteps: [] },
      }),
    );
    await waitFor(() => expect(onCreated).toHaveBeenCalledTimes(1));
  });

  it("sends canary steps parsed from the comma-separated weights", async () => {
    const createRelease = vi.fn().mockResolvedValue({ releaseId: "rel-2" });
    setup(createRelease);

    await choose("Build", /abc1234/);
    await choose("Rollout strategy", "Canary");
    await userEvent.type(screen.getByLabelText("Canary steps (traffic %)"), "10, 50, 100");
    await userEvent.click(screen.getByRole("button", { name: "Create release" }));

    await waitFor(() =>
      expect(createRelease).toHaveBeenCalledWith(
        expect.objectContaining({
          rolloutStrategy: {
            type: RolloutType.CANARY,
            canarySteps: [{ weight: 10 }, { weight: 50 }, { weight: 100 }],
          },
        }),
      ),
    );
  });

  it("omits the port for a worker (no port entered)", async () => {
    const createRelease = vi.fn().mockResolvedValue({ releaseId: "rel-3" });
    setup(createRelease);

    await choose("Build", /abc1234/);
    await userEvent.click(screen.getByRole("button", { name: "Create release" }));

    await waitFor(() =>
      expect(createRelease).toHaveBeenCalledWith(expect.objectContaining({ container: { env: [] } })),
    );
  });

  it("sends literal environment variables and the chosen config revision", async () => {
    const createRelease = vi.fn().mockResolvedValue({ releaseId: "rel-4" });
    setup(createRelease);

    await choose("Build", /abc1234/);
    await userEvent.type(screen.getByLabelText("Environment variables"), "LOG_LEVEL=debug{Enter}URL=http://x?a=b");
    await choose("Config", "app-2");
    await userEvent.click(screen.getByRole("button", { name: "Create release" }));

    await waitFor(() =>
      expect(createRelease).toHaveBeenCalledWith(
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

  it("rejects a malformed environment variable line before calling the server", async () => {
    const createRelease = vi.fn();
    setup(createRelease);

    await choose("Build", /abc1234/);
    await userEvent.type(screen.getByLabelText("Environment variables"), "NOEQ");
    await userEvent.click(screen.getByRole("button", { name: "Create release" }));

    expect(await screen.findByText(/Environment variables: line 1/)).toBeTruthy();
    expect(createRelease).not.toHaveBeenCalled();
  });

  it("shows the server's error message when creation fails", async () => {
    setup(vi.fn().mockRejectedValue(new ConnectError("quota exceeded", Code.ResourceExhausted)));

    await choose("Build", /abc1234/);
    await userEvent.click(screen.getByRole("button", { name: "Create release" }));

    expect(await screen.findByText(/quota exceeded/)).toBeTruthy();
  });

  it("disables the button until a build is chosen", async () => {
    setup(vi.fn());
    await screen.findByRole("combobox", { name: "Build" });
    expect((screen.getByRole("button", { name: "Create release" }) as HTMLButtonElement).disabled).toBe(true);
  });
});
