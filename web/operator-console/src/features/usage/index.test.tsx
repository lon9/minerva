import { Granularity } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { renderFeature as renderInShell } from "../../test/render-feature";
import UsageFeature from "./index";

vi.mock("@minerva/auth", () => ({ useAuth: vi.fn() }));
vi.mock("../../lib/operator-api-clients", () => ({ buildOperatorApiClients: vi.fn() }));

function renderFeature(overrides: Record<string, unknown> = {}, route = "/") {
  const api = {
    getCollectorStatus: vi.fn().mockResolvedValue({
      sources: [
        {
          source: "compute",
          lastOkPeriodStartTime: { seconds: 1760000000n },
          lagSeconds: 5400n,
          failedPeriodStartTimes: [{ seconds: 1760003600n }],
          lastError: "prometheus unreachable",
          gapPeriods: 2,
        },
        { source: "build", failedPeriodStartTimes: [], lastError: "", gapPeriods: 0 },
        {
          source: "registry",
          failedPeriodStartTimes: [{ seconds: 1760003600n }],
          lastError: "registry_storage is incomplete",
          gapPeriods: 71,
        },
      ],
    }),
    listUsageAcrossProjects: vi.fn().mockResolvedValue({
      unit: "core_seconds",
      nextPageToken: "",
      projects: [
        { projectId: "p-big", organizationId: "org-1", quantity: String(7200), incompleteHours: 0 },
        { projectId: "p-gap", organizationId: "org-2", quantity: undefined, incompleteHours: 24 },
      ],
    }),
    getOrganizationUsage: vi.fn().mockResolvedValue({
      totals: [{ meter: "compute_cpu", unit: "core_seconds", quantity: String(36000), incompleteHours: 3 }],
      projects: [
        {
          projectId: "p-1",
          meters: [{ meter: "compute_cpu", unit: "core_seconds", quantity: String(36000), incompleteHours: 3 }],
        },
      ],
    }),
    exportUsage: vi.fn().mockImplementation(async function* () {
      yield {
        records: [
          {
            projectId: "p-1",
            clusterId: "c",
            service: "application",
            meter: "compute_cpu",
            periodStartTime: { seconds: 1760000000n, nanos: 0 },
            organizationId: "org-1",
            quantity: "1",
            unit: "core_seconds",
            complete: true,
            incompleteHours: 0,
          },
        ],
      };
    }),
    ...overrides,
  };
  vi.mocked(useAuth).mockReturnValue({} as any);
  vi.mocked(buildOperatorApiClients).mockReturnValue({ meteringPlatform: api } as any);
  renderInShell(<UsageFeature />, { route });
  return api;
}

// The API names: a request with another key is accepted by the type checker and silently loses its range.
const RANGE = {
  startTime: { seconds: expect.any(BigInt) },
  endTime: { seconds: expect.any(BigInt) },
};

describe("Operator UsageFeature", () => {
  beforeEach(() => {
    URL.createObjectURL = vi.fn().mockReturnValue("blob:csv");
    URL.revokeObjectURL = vi.fn();
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  });

  it("shows each collector's lag, failed periods, gaps and last error", async () => {
    renderFeature();

    const row = (await screen.findByText("compute")).closest("tr") as HTMLElement;
    expect(within(row).getByText("1h 30m")).toBeTruthy();
    expect(within(row).getByText("prometheus unreachable")).toBeTruthy();
    expect(within(row).getByText("2")).toBeTruthy();
    const buildRow = screen.getByRole("cell", { name: "build" }).closest("tr") as HTMLElement;
    expect(within(buildRow).getByText("no successful run")).toBeTruthy();
  });

  it("tells a source that is still failing apart from one that never ran", async () => {
    renderFeature();

    const registryRow = (await screen.findByRole("cell", { name: "registry" })).closest("tr") as HTMLElement;
    expect(within(registryRow).getByText("not succeeded yet, retrying")).toBeTruthy();
    expect(within(registryRow).getByText("registry_storage is incomplete")).toBeTruthy();
  });

  it("ranks projects for a meter and never shows a missing quantity as zero", async () => {
    const api = renderFeature();

    const row = (await screen.findByText("p-big")).closest("tr") as HTMLElement;
    expect(within(row).getByText("2 core-hours")).toBeTruthy();
    const gapRow = screen.getByText("p-gap").closest("tr") as HTMLElement;
    expect(within(gapRow).getByText("no complete data")).toBeTruthy();
    expect(api.listUsageAcrossProjects).toHaveBeenCalledWith(
      expect.objectContaining({ meter: "compute_cpu", ...RANGE }),
    );
  });

  it("looks up an organization's totals and per-project usage", async () => {
    const user = userEvent.setup();
    const api = renderFeature();

    await user.type(screen.getByLabelText(/organization id/i), "org-1");
    await user.click(screen.getByRole("button", { name: /look up/i }));

    await waitFor(() =>
      expect(api.getOrganizationUsage).toHaveBeenCalledWith(
        expect.objectContaining({ organizationId: "org-1", ...RANGE }),
      ),
    );
    const totals = await screen.findByRole("table", { name: /organization totals/i });
    expect(within(totals).getByText("10 core-hours")).toBeTruthy();
    expect(within(totals).getByText("3")).toBeTruthy();
  });

  it("refuses to export without a reason and sends it when given", async () => {
    const user = userEvent.setup();
    const api = renderFeature();
    const exportButton = await screen.findByRole("button", { name: /export csv/i });

    expect((exportButton as HTMLButtonElement).disabled).toBe(true);
    await user.type(screen.getByLabelText(/reason/i), "monthly reconciliation");
    await user.click(exportButton);

    await waitFor(() =>
      expect(api.exportUsage).toHaveBeenCalledWith(
        expect.objectContaining({
          reason: "monthly reconciliation",
          granularity: Granularity.DAY,
          ...RANGE,
        }),
      ),
    );
    await waitFor(() => expect(URL.createObjectURL).toHaveBeenCalled());
  });

  it("shows a retryable error when the collector status cannot be loaded", async () => {
    const getCollectorStatus = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ sources: [{ source: "build", failedPeriodStartTimes: [], lastError: "", gapPeriods: 0 }] });
    renderFeature({ getCollectorStatus });

    expect(await screen.findByText("Could not load collector status")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("cell", { name: "build" })).toBeTruthy();
  });

  it("shows a retryable error when the project ranking cannot be loaded", async () => {
    renderFeature({ listUsageAcrossProjects: vi.fn().mockRejectedValue(new Error("boom")) });

    expect(await screen.findByText("Could not load usage")).toBeTruthy();
  });

  it("keeps the ranking's meter and range in the URL and opens a shared link on them", async () => {
    const user = userEvent.setup();
    const api = renderFeature();
    await screen.findByText("p-big");
    const section = screen.getByRole("region", { name: "Top projects" });

    await user.click(within(section).getByRole("combobox", { name: "Meter" }));
    await user.click(await screen.findByRole("option", { name: "build" }));
    await user.click(within(section).getByRole("combobox", { name: "Range" }));
    await user.click(await screen.findByRole("option", { name: "Last 7 days" }));

    await waitFor(() =>
      expect(api.listUsageAcrossProjects).toHaveBeenLastCalledWith(expect.objectContaining({ meter: "build" })),
    );
    expect(screen.getByTestId("location").textContent).toBe("/?meter=build&range=7d");
  });

  it("opens with the meter and range from a shared link, ignoring unknown values", async () => {
    const api = renderFeature({}, "/?meter=object_storage&range=bogus");

    await waitFor(() =>
      expect(api.listUsageAcrossProjects).toHaveBeenCalledWith(expect.objectContaining({ meter: "object_storage" })),
    );
  });

  it("loads more projects when the server has another page", async () => {
    const user = userEvent.setup();
    const listUsageAcrossProjects = vi
      .fn()
      .mockResolvedValueOnce({
        unit: "core_seconds",
        nextPageToken: "t2",
        projects: [{ projectId: "p-big", organizationId: "o", quantity: "7200", incompleteHours: 0 }],
      })
      .mockResolvedValueOnce({
        unit: "core_seconds",
        nextPageToken: "",
        projects: [{ projectId: "p-next", organizationId: "o", quantity: "3600", incompleteHours: 0 }],
      });
    renderFeature({ listUsageAcrossProjects });

    await user.click(await screen.findByRole("button", { name: "Load more" }));

    expect(await screen.findByText("p-next")).toBeTruthy();
    expect(listUsageAcrossProjects).toHaveBeenLastCalledWith(expect.objectContaining({ pageToken: "t2" }));
  });

  it("shows a retryable error when the organization lookup fails", async () => {
    const user = userEvent.setup();
    renderFeature({ getOrganizationUsage: vi.fn().mockRejectedValue(new Error("not found")) });

    await user.type(screen.getByLabelText(/organization id/i), "org-x");
    await user.click(screen.getByRole("button", { name: /look up/i }));

    expect(await screen.findByText("Could not load organization usage")).toBeTruthy();
  });

  it("keeps the organization lookup in the URL", async () => {
    const user = userEvent.setup();
    renderFeature();

    await user.type(screen.getByLabelText(/organization id/i), "org-1");
    await user.click(screen.getByRole("button", { name: /look up/i }));

    await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("org=org-1"));
  });

  it("tells the Operator when the export fails", async () => {
    const user = userEvent.setup();
    renderFeature({
      // biome-ignore lint/correctness/useYield: throws before yielding on purpose
      exportUsage: vi.fn().mockImplementation(async function* () {
        throw new Error("export denied");
      }),
    });
    await user.type(await screen.findByLabelText(/reason/i), "audit");

    await user.click(screen.getByRole("button", { name: /export csv/i }));

    expect(await screen.findByText(/export denied/)).toBeTruthy();
  });

  it("confirms an export with the number of records", async () => {
    const user = userEvent.setup();
    renderFeature();
    await user.type(await screen.findByLabelText(/reason/i), "audit");

    await user.click(screen.getByRole("button", { name: /export csv/i }));

    expect(await screen.findByText("Exported 1 record")).toBeTruthy();
  });
});
