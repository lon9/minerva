import { ResourcePhase } from "@minerva/api-client";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { createMockApiClients, FN_ID, FN_ROUTE, renderFunctions } from "./test-fixtures";

const versions = [
  {
    functionVersionId: "fnv-2",
    status: { phase: ResourcePhase.AVAILABLE, reason: "Ready", message: "" },
    buildId: "b2",
    conditions: [],
  },
  {
    functionVersionId: "fnv-1",
    status: { phase: ResourcePhase.IN_PROGRESS, reason: "Pending", message: "" },
    buildId: "b1",
    conditions: [],
  },
  {
    functionVersionId: "fnv-0",
    status: { phase: ResourcePhase.FAILED, reason: "Failed", message: "" },
    buildId: "b0",
    conditions: [],
  },
];

function renderVersions(overrides: Record<string, unknown> = {}) {
  return renderFunctions(
    createMockApiClients({
      functionAdmin: { listFunctionVersions: vi.fn().mockResolvedValue({ versions }), ...overrides },
    }),
    `${FN_ROUTE}/versions`,
  );
}

describe("FunctionVersions", () => {
  it("lists the versions with their build and phase, marking the active one", async () => {
    const apiClients = renderVersions();

    expect(await screen.findByText("fnv-1")).toBeTruthy();
    expect(screen.getByText("b1")).toBeTruthy();
    expect(screen.getByText("Pending")).toBeTruthy();
    expect(screen.getByText("Failed")).toBeTruthy();
    expect(screen.getByText("Active")).toBeTruthy();
    expect(apiClients.functionAdmin.listFunctionVersions).toHaveBeenCalledWith(
      expect.objectContaining({ functionId: FN_ID }),
    );
  });

  it("activates a non-active version and toasts", async () => {
    const user = userEvent.setup();
    const apiClients = renderVersions();

    expect(screen.queryByRole("button", { name: "Activate fnv-2" })).toBeNull();
    await user.click(await screen.findByRole("button", { name: "Activate fnv-1" }));

    await waitFor(() =>
      expect(apiClients.functionAdmin.activateFunctionVersion).toHaveBeenCalledWith(
        expect.objectContaining({ functionId: FN_ID, functionVersionId: "fnv-1" }),
      ),
    );
    expect(await screen.findByText("Version activated")).toBeTruthy();
  });

  it("does not offer Activate on the active version", async () => {
    renderVersions();

    await screen.findByText("fnv-1");

    expect(screen.queryByRole("button", { name: "Activate fnv-2" })).toBeNull();
  });

  it("toasts the server's error when activation fails", async () => {
    const user = userEvent.setup();
    renderVersions({ activateFunctionVersion: vi.fn().mockRejectedValue(new Error("version failed to build")) });

    await user.click(await screen.findByRole("button", { name: "Activate fnv-1" }));

    expect(await screen.findByText(/version failed to build/)).toBeTruthy();
  });

  it("shows an empty message when nothing has been deployed", async () => {
    renderVersions({ listFunctionVersions: vi.fn().mockResolvedValue({ versions: [] }) });

    expect(await screen.findByText("No versions yet.")).toBeTruthy();
  });

  it("offers a retry when the versions fail to load", async () => {
    const user = userEvent.setup();
    renderVersions({
      listFunctionVersions: vi.fn().mockRejectedValueOnce(new Error("boom")).mockResolvedValue({ versions }),
    });

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("fnv-1")).toBeTruthy();
  });
});
