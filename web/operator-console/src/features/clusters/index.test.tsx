import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { ClusterInfoSchema, ListClustersResponseSchema } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { renderFeature } from "../../test/render-feature";
import ClustersFeature from "./index";

vi.mock("@minerva/auth", () => ({ useAuth: vi.fn() }));
vi.mock("../../lib/operator-api-clients", () => ({ buildOperatorApiClients: vi.fn() }));

function render(listClusters: ReturnType<typeof vi.fn>, setClusterState = vi.fn()) {
  vi.mocked(useAuth).mockReturnValue({} as never);
  vi.mocked(buildOperatorApiClients).mockReturnValue({
    projectPlatformAdmin: { listClusters, setClusterState },
  } as never);
  return renderFeature(<ClustersFeature />);
}

beforeEach(() => vi.clearAllMocks());

describe("ClustersFeature", () => {
  it("lists each cluster with its state and reserved share of capacity", async () => {
    render(
      vi.fn().mockResolvedValue(
        create(ListClustersResponseSchema, {
          clusters: [
            create(ClusterInfoSchema, {
              clusterId: "default",
              arch: "amd64",
              state: "ACTIVE",
              placementUnits: 40000,
              capacityUnits: 50000,
              reservedUnits: 1200,
              reservedFunctions: 30,
              functionPlacement: 2400,
              functionCapacity: 3000,
              apiServerUrl: "https://a.example",
            }),
            create(ClusterInfoSchema, {
              clusterId: "west",
              arch: "arm64",
              state: "DRAINING",
              placementUnits: 80,
              capacityUnits: 100,
              reservedUnits: 95,
              reservedFunctions: 4,
              functionPlacement: 8,
              functionCapacity: 10,
              apiServerUrl: "https://b.example",
            }),
          ],
        }),
      ),
    );

    const west = (await screen.findByText("west")).closest("tr") as HTMLElement;
    expect(within(west).getByText("Draining")).toBeTruthy();
    expect(within(west).getByText("arm64")).toBeTruthy();
    expect(within(west).getByText(/95 \/ 100 \(95%\)/)).toBeTruthy();
    expect(within(west).getByText("Nearly full")).toBeTruthy();
    expect(within(west).getByText("No new Projects")).toBeTruthy();
    expect(within(west).getByText("4 / 10")).toBeTruthy();
    expect(within(west).getByText("80 units / 8 Functions")).toBeTruthy();
    const main = screen.getByText("default").closest("tr") as HTMLElement;
    expect(within(main).getByText(/1,200 \/ 50,000 \(2%\)/)).toBeTruthy();
    expect(within(main).queryByText("Nearly full")).toBeNull();
    expect(within(main).queryByText("No new Projects")).toBeNull();
    expect(within(main).getByText("30 / 3,000")).toBeTruthy();
    expect(within(main).getByText("40,000 units / 2,400 Functions")).toBeTruthy();
  });

  it("shows the error, not an empty list, when loading fails", async () => {
    render(vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable)));

    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByText("No clusters registered")).toBeNull();
  });

  it("explains an empty registry", async () => {
    render(vi.fn().mockResolvedValue(create(ListClustersResponseSchema, { clusters: [] })));

    expect(await screen.findByText("No clusters registered")).toBeTruthy();
  });

  it("activates a verified standby cluster after confirmation", async () => {
    const setClusterState = vi.fn().mockResolvedValue({});
    const listClusters = vi.fn().mockResolvedValue(
      create(ListClustersResponseSchema, {
        clusters: [create(ClusterInfoSchema, { clusterId: "spare", state: "STANDBY", verified: true })],
      }),
    );
    render(listClusters, setClusterState);
    const row = (await screen.findByText("spare")).closest("tr") as HTMLElement;
    expect(within(row).getByText("Standby")).toBeTruthy();

    await userEvent.click(within(row).getByRole("button", { name: "Activate" }));
    expect(setClusterState).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("alertdialog");
    await userEvent.click(within(dialog).getByRole("button", { name: "Activate" }));

    expect(setClusterState).toHaveBeenCalledWith({ clusterId: "spare", state: "ACTIVE" });
    await vi.waitFor(() => expect(listClusters).toHaveBeenCalledTimes(2));
  });

  it("cannot activate a cluster without a current acceptance check", async () => {
    render(
      vi.fn().mockResolvedValue(
        create(ListClustersResponseSchema, {
          clusters: [create(ClusterInfoSchema, { clusterId: "spare", state: "STANDBY", verified: false })],
        }),
      ),
    );

    const row = (await screen.findByText("spare")).closest("tr") as HTMLElement;

    expect(within(row).getByText("Not verified")).toBeTruthy();
    expect((within(row).getByRole("button", { name: "Activate" }) as HTMLButtonElement).disabled).toBe(true);
    expect((within(row).getByRole("button", { name: "Drain" }) as HTMLButtonElement).disabled).toBe(false);
  });
});
