import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { buildStatus } from "../../test/status-fixtures";
import { FunctionBuildProgress } from "./function-build-progress";
import { createMockApiClients, ENV_ID, FN_ID, PROJECT_ID } from "./test-fixtures";

function renderProgress(build: Record<string, unknown>) {
  const apiClients = createMockApiClients({
    buildAdmin: { getBuild: vi.fn().mockResolvedValue({ buildId: "b-1", conditions: [], logsRef: "", ...build }) },
  });
  renderFeature(
    <FunctionBuildProgress
      apiClients={apiClients}
      projectId={PROJECT_ID}
      environmentId={ENV_ID}
      functionId={FN_ID}
      buildId="b-1"
    />,
  );
  return apiClients;
}

describe("FunctionBuildProgress", () => {
  it("shows the build id and a running badge while the build is in flight", async () => {
    const apiClients = renderProgress({ status: buildStatus(2) });

    expect(await screen.findByText("Build b-1 started.")).toBeTruthy();
    expect(await screen.findByText("Running")).toBeTruthy();
    expect(apiClients.buildAdmin.getBuild).toHaveBeenCalledWith({
      projectId: PROJECT_ID,
      environmentId: ENV_ID,
      buildId: "b-1",
    });
  });

  it("shows the failure reason when the build fails", async () => {
    renderProgress({
      status: buildStatus(4, "QuotaExceeded", "no build seconds left"),
      conditions: [{ type: "Succeeded", status: "False", reason: "QuotaExceeded", message: "no build seconds left" }],
    });

    expect(await screen.findByText("Failed")).toBeTruthy();
    expect(screen.getByText("QuotaExceeded: no build seconds left")).toBeTruthy();
  });

  it("refreshes the version list once the build reaches a terminal phase", async () => {
    const apiClients = renderProgress({ status: buildStatus(3) });

    await screen.findByText("Succeeded");
    await waitFor(() => expect(apiClients.buildAdmin.getBuild).toHaveBeenCalled());
  });

  it("opens the build logs on demand", async () => {
    const user = userEvent.setup();
    const apiClients = renderProgress({ status: buildStatus(2), logsRef: "logs/b-1" });

    await user.click(await screen.findByRole("button", { name: "Logs" }));

    expect(await screen.findByText("step 1")).toBeTruthy();
    expect(apiClients.buildAdmin.getBuildLogs).toHaveBeenCalledWith({
      projectId: PROJECT_ID,
      environmentId: ENV_ID,
      buildId: "b-1",
    });
  });

  it("hides the logs button until the build has a log", async () => {
    renderProgress({ status: buildStatus(1) });

    await screen.findByText("Pending");
    expect(screen.queryByRole("button", { name: "Logs" })).toBeNull();
  });
});
