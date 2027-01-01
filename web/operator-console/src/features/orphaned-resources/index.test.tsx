import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  ListOrphanedResourcesResponseSchema,
  OrphanedResourceSchema,
  OrphanKindCountSchema,
} from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { renderFeature as renderInShell } from "../../test/render-feature";
import OrphanedResourcesFeature from "./index";

vi.mock("@minerva/auth", () => ({ useAuth: vi.fn() }));
vi.mock("../../lib/operator-api-clients", () => ({ buildOperatorApiClients: vi.fn() }));

const FIXED_NOW = new Date("2026-10-07T00:00:00Z");

const KINDS = ["Environment", "Application", "Build", "Release", "ConfigRevision", "Job"];

function response(resources: Record<string, unknown>[], overrides: Record<string, unknown> = {}) {
  const counts = KINDS.map((kind) =>
    create(OrphanKindCountSchema, { kind, count: resources.filter((r) => r.kind === kind).length }),
  );
  return create(ListOrphanedResourcesResponseSchema, {
    resources: resources.map((r) => create(OrphanedResourceSchema, r)),
    counts,
    checkTime: timestampFromDate(new Date("2026-10-06T23:59:00Z")),
    ...overrides,
  });
}

const application = {
  kind: "Application",
  name: "web-1",
  namespace: "env-e-1",
  clusterId: "west",
  projectId: "p-gone",
  environmentId: "e-1",
  projectMissing: true,
  createTime: timestampFromDate(new Date("2026-10-04T18:00:00Z")),
};

function renderFeature(listOrphanedResources: ReturnType<typeof vi.fn>, route = "/") {
  vi.mocked(useAuth).mockReturnValue({} as any);
  vi.mocked(buildOperatorApiClients).mockReturnValue({
    applicationPlatformAdmin: { listOrphanedResources },
  } as any);
  return renderInShell(<OrphanedResourcesFeature now={() => FIXED_NOW} />, { route });
}

async function chooseKind(user: ReturnType<typeof userEvent.setup>, name: string): Promise<void> {
  await user.click(screen.getByRole("combobox", { name: "Kind" }));
  await user.click(await screen.findByRole("option", { name }));
}

describe("OrphanedResourcesFeature", () => {
  beforeEach(() => {
    vi.mocked(useAuth).mockReset();
    vi.mocked(buildOperatorApiClients).mockReset();
  });

  it("lists each orphan with where it lives and what is missing", async () => {
    renderFeature(vi.fn().mockResolvedValue(response([application])));

    const row = (await screen.findByText("web-1")).closest("tr")!;

    expect(within(row).getByText("Application")).toBeTruthy();
    expect(within(row).getByText("west")).toBeTruthy();
    expect(within(row).getByText("env-e-1")).toBeTruthy();
    expect(within(row).getByText("p-gone")).toBeTruthy();
    expect(within(row).getByText("e-1")).toBeTruthy();
    expect(within(row).getByText("Project")).toBeTruthy();
    expect(within(row).getByText("2d")).toBeTruthy();
  });

  it("shows a count for every kind, including kinds with none", async () => {
    renderFeature(vi.fn().mockResolvedValue(response([application])));

    await screen.findByText("web-1");

    for (const kind of KINDS) {
      expect(screen.getByTestId(`count-${kind}`)).toBeTruthy();
    }
    expect(screen.getByTestId("count-Application").textContent).toContain("1");
    expect(screen.getByTestId("count-Build").textContent).toContain("0");
  });

  it("says nothing is orphaned only after a successful check that found none", async () => {
    renderFeature(vi.fn().mockResolvedValue(response([])));

    expect(await screen.findByText("No orphaned resources")).toBeTruthy();
  });

  it("shows the failure, never an empty state, when the check fails", async () => {
    renderFeature(vi.fn().mockRejectedValue(new ConnectError("orphan check failed", Code.Internal)));

    expect(await screen.findByText("Could not check for orphaned resources")).toBeTruthy();
    expect(screen.queryByText("No orphaned resources")).toBeNull();
  });

  it("does not keep showing an all-clear when a later check fails", async () => {
    const user = userEvent.setup();
    const list = vi
      .fn()
      .mockResolvedValueOnce(response([]))
      .mockRejectedValueOnce(new ConnectError("orphan check failed", Code.Internal));
    renderFeature(list);
    await screen.findByText("No orphaned resources");

    await user.click(screen.getByRole("button", { name: "Check again" }));

    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByText("No orphaned resources")).toBeNull();
    expect(screen.queryByText(/Checked at/)).toBeNull();
  });

  it("shows no result while the first check is still running", async () => {
    renderFeature(vi.fn().mockReturnValue(new Promise(() => {})));

    expect(await screen.findByRole("button", { name: "Checking…" })).toBeTruthy();
    expect(screen.queryByText("No orphaned resources")).toBeNull();
  });

  it("explains an empty table when the chosen kind is not in the cut-off list", async () => {
    const user = userEvent.setup();
    const resp = response([application], { truncated: true });
    resp.counts.find((c) => c.kind === "Build")!.count = 5;
    renderFeature(vi.fn().mockResolvedValue(resp));
    await screen.findByText("web-1");

    await chooseKind(user, "Build");

    expect(screen.getByText(/No Build rows in the list/)).toBeTruthy();
    expect(screen.getByText(/cut off/)).toBeTruthy();
  });

  it("says which clusters were not checked and does not claim there are no orphans", async () => {
    renderFeature(vi.fn().mockResolvedValue(response([], { unreachableClusterIds: ["wl2"] })));

    expect(await screen.findByText(/wl2/)).toBeTruthy();
    expect(screen.queryByText("No orphaned resources")).toBeNull();
  });

  it("keeps the chosen kind in the URL and opens a shared link on it", async () => {
    const user = userEvent.setup();
    const resources = [application, { ...application, kind: "Build", name: "build-1" }];
    const { unmount } = renderFeature(vi.fn().mockResolvedValue(response(resources)));
    await screen.findByText("web-1");

    await chooseKind(user, "Build");

    expect(screen.getByTestId("location").textContent).toBe("/?kind=Build");
    unmount();

    renderFeature(vi.fn().mockResolvedValue(response(resources)), "/?kind=Build");
    expect(await screen.findByText("build-1")).toBeTruthy();
    expect(screen.queryByText("web-1")).toBeNull();
  });

  it("falls back to every kind for an unknown kind in the URL", async () => {
    renderFeature(vi.fn().mockResolvedValue(response([application])), "/?kind=Bogus");

    expect(await screen.findByText("web-1")).toBeTruthy();
  });

  it("filters the listed rows by name through the URL", async () => {
    const user = userEvent.setup();
    renderFeature(vi.fn().mockResolvedValue(response([application, { ...application, name: "api-2" }])));
    await screen.findByText("web-1");

    await user.type(screen.getByRole("searchbox", { name: "Filter orphaned resources" }), "api");

    expect(screen.queryByText("web-1")).toBeNull();
    expect(screen.getByText("api-2")).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toBe("/?q=api");
  });

  it("names both owners when the Project and the Environment are both gone", async () => {
    renderFeature(vi.fn().mockResolvedValue(response([{ ...application, environmentMissing: true }])));

    expect(await screen.findByText("Project and Environment")).toBeTruthy();
  });

  it("renders a hostile resource name as text", async () => {
    renderFeature(vi.fn().mockResolvedValue(response([{ ...application, name: "<img src=x onerror=alert(1)>" }])));

    expect(await screen.findByText("<img src=x onerror=alert(1)>")).toBeTruthy();
    expect(document.querySelector("img")).toBeNull();
  });

  it("warns that the list is cut off and the counts are the full total", async () => {
    renderFeature(vi.fn().mockResolvedValue(response([application], { truncated: true })));

    expect(await screen.findByText(/more orphaned resources than are listed/i)).toBeTruthy();
  });

  it("says nothing is deleted automatically", async () => {
    renderFeature(vi.fn().mockResolvedValue(response([application])));

    expect(await screen.findByText(/never deletes anything/i)).toBeTruthy();
  });

  it("narrows the list to one kind", async () => {
    const user = userEvent.setup();
    renderFeature(
      vi.fn().mockResolvedValue(response([application, { ...application, kind: "Build", name: "build-1" }])),
    );
    await screen.findByText("web-1");

    await chooseKind(user, "Build");

    expect(screen.queryByText("web-1")).toBeNull();
    expect(screen.getByText("build-1")).toBeTruthy();
  });

  it("runs the check again when asked", async () => {
    const user = userEvent.setup();
    const list = vi.fn().mockResolvedValue(response([application]));
    renderFeature(list);
    await screen.findByText("web-1");

    await user.click(screen.getByRole("button", { name: "Check again" }));

    await waitFor(() => expect(list).toHaveBeenCalledTimes(2));
  });
});
