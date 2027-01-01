import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { FunctionDeployForm } from "./function-deploy-form";
import { FunctionSourceEditor } from "./function-source-editor";
import { createMockApiClients, ENV_ID, FN_ID, PROJECT_ID } from "./test-fixtures";

vi.mock("./code-editor", () => ({ default: () => <textarea aria-label="File content" /> }));

const arm64Clients = () =>
  createMockApiClients({
    projectAdmin: { getProject: vi.fn().mockResolvedValue({ clusterArch: "arm64" }) },
    functionAdmin: {
      getFunctionSource: vi.fn().mockResolvedValue({
        functionVersionId: "fnv-1",
        runtime: "python",
        entryPoint: "hello",
        files: [{ path: "main.py", content: "x" }],
      }),
    },
  });

// Function source is built with Buildpacks, which has no arm64 builder (ADR-0144).
describe("Function deployment on an arm64 cluster", () => {
  it("offers only a prebuilt image", async () => {
    const user = userEvent.setup();
    const apiClients = arm64Clients();
    renderFeature(
      <FunctionDeployForm apiClients={apiClients} projectId={PROJECT_ID} environmentId={ENV_ID} functionId={FN_ID} />,
    );

    expect(await screen.findByText(/only from a prebuilt image/)).toBeTruthy();
    expect(screen.queryByLabelText("Git URL")).toBeNull();
    await user.click(screen.getByRole("combobox", { name: "Source" }));
    expect(screen.queryByRole("option", { name: /Git/ })).toBeNull();
    await user.keyboard("{Escape}");
    await user.type(screen.getByLabelText("Image"), "reg/f@sha256:abc");
    await user.click(screen.getByRole("button", { name: "Deploy" }));

    await waitFor(() =>
      expect(apiClients.functionAdmin.deployFunction).toHaveBeenCalledWith(
        expect.objectContaining({ source: { source: { case: "existingImage", value: "reg/f@sha256:abc" } } }),
      ),
    );
  });

  it("does not deploy from the inline source editor", async () => {
    renderFeature(
      <FunctionSourceEditor
        apiClients={arm64Clients()}
        projectId={PROJECT_ID}
        environmentId={ENV_ID}
        functionId={FN_ID}
        name="hello"
        onClose={() => undefined}
      />,
    );

    expect(await screen.findByText(/only from a prebuilt image/)).toBeTruthy();
    expect((screen.getByRole("button", { name: /deploy/i }) as HTMLButtonElement).disabled).toBe(true);
  });
});
